// Command mahiru-panel runs the Mahiru control panel.
package main

import (
	"bufio"
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"golang.org/x/term"

	"mahiru/internal/auth"
	"mahiru/internal/config"
	"mahiru/internal/database"
	"mahiru/internal/model"
	"mahiru/internal/panel"
	"mahiru/internal/version"
)

func usage() {
	fmt.Fprintf(os.Stderr, `Mahiru panel %s

Usage:
  mahiru-panel serve [--config path]
  mahiru-panel setup-token [--config path]   (the setup link of a panel not set up yet)
  mahiru-panel init [--username NAME] [--random] [--public-url URL] [--site-name NAME] [--config path]
  mahiru-panel site [--public-url URL] [--name NAME] [--config path]
  mahiru-panel tls self-signed --host IP_OR_NAME[,...] | tls pin [--config path]
  mahiru-panel admin list [--config path]
  mahiru-panel admin create --username NAME [--random] [--config path]
  mahiru-panel admin reset-password --username NAME [--random] [--reset-2fa] [--config path]
  (passwords come from the terminal, stdin or MAHIRU_ADMIN_PASSWORD; --random prints a generated one)
  mahiru-panel migrate [status|up] [--config path]
  mahiru-panel backup create [--config path]
  mahiru-panel version
`, version.Version)
}

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "serve":
		err = serve(os.Args[2:])
	case "admin":
		err = adminCmd(os.Args[2:])
	case "init":
		err = initCmd(os.Args[2:])
	case "setup-token":
		err = setupTokenCmd(os.Args[2:])
	case "site":
		err = siteCmd(os.Args[2:])
	case "tls":
		err = tlsCmd(os.Args[2:])
	case "migrate":
		err = migrateCmd(os.Args[2:])
	case "backup":
		err = backupCmd(os.Args[2:])
	case "version", "--version", "-v":
		fmt.Printf("mahiru-panel %s (commit %s, built %s)\n", version.Version, version.Commit, version.BuildDate)
	case "help", "-h", "--help":
		usage()
	default:
		usage()
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func loadConfig(fs *flag.FlagSet, args []string) (config.Panel, error) {
	path := fs.String("config", envOr("MAHIRU_CONFIG", "/etc/mahiru/panel.yaml"), "config file")
	if err := fs.Parse(args); err != nil {
		return config.Panel{}, err
	}
	return config.Load(*path)
}

func envOr(k, d string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return d
}

func serve(args []string) error {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	cfg, err := loadConfig(fs, args)
	if err != nil {
		return err
	}
	closer, err := panel.SetupLogging(cfg.Log)
	if err != nil {
		return err
	}
	defer closer.Close()
	slog.Info("starting mahiru panel", "version", version.Version, "db", cfg.Database.Driver)
	app, err := panel.New(cfg)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return app.Run(ctx)
}

func readPassword(prompt string) (string, error) {
	if v := os.Getenv("MAHIRU_ADMIN_PASSWORD"); v != "" {
		return v, nil
	}
	fmt.Fprint(os.Stderr, prompt)
	if term.IsTerminal(int(os.Stdin.Fd())) {
		b, err := term.ReadPassword(int(os.Stdin.Fd()))
		fmt.Fprintln(os.Stderr)
		return string(b), err
	}
	line, err := bufio.NewReader(os.Stdin).ReadString('\n')
	return strings.TrimRight(line, "\r\n"), err
}

func adminCmd(args []string) error {
	if len(args) < 1 {
		usage()
		return fmt.Errorf("missing admin subcommand")
	}
	sub := args[0]
	fs := flag.NewFlagSet("admin "+sub, flag.ExitOnError)
	username := fs.String("username", "", "administrator username")
	email := fs.String("email", "", "email (create only)")
	random := fs.Bool("random", false, "generate the password and print it")
	reset2FA := fs.Bool("reset-2fa", false, "also turn off two-factor authentication (reset-password)")
	cfg, err := loadConfig(fs, args[1:])
	if err != nil {
		return err
	}
	db, err := panel.OpenStorage(cfg)
	if err != nil {
		return err
	}
	if sub == "list" {
		return adminList(db)
	}
	if *username == "" {
		return fmt.Errorf("--username is required")
	}
	pw, err := newPassword(*random)
	if err != nil {
		return err
	}
	hash, err := auth.HashPassword(pw)
	if err != nil {
		return err
	}
	switch sub {
	case "create":
		var role model.Role
		if err := db.Where("name = ?", "super_admin").Take(&role).Error; err != nil {
			return err
		}
		a := model.Admin{Username: *username, Email: *email, PasswordHash: hash, RoleID: role.ID, Status: model.StatusActive}
		if err := db.Create(&a).Error; err != nil {
			return err
		}
		fmt.Println("created super administrator", a.Username)
	case "reset-password":
		up := map[string]any{"password_hash": hash, "status": model.StatusActive}
		if *reset2FA {
			up["totp_enabled"] = false
			up["totp_secret"] = ""
		}
		res := db.Model(&model.Admin{}).Where("username = ?", *username).Updates(up)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return fmt.Errorf("administrator %q not found (admin list shows them)", *username)
		}
		db.Where("subject_kind = ? AND subject_id IN (?)", auth.KindAdmin,
			db.Model(&model.Admin{}).Select("id").Where("username = ?", *username)).Delete(&model.Session{})
		fmt.Println("password reset for", *username)
	default:
		return fmt.Errorf("unknown admin subcommand %q", sub)
	}
	if *random {
		fmt.Println("password:", pw)
	}
	return nil
}

func migrateCmd(args []string) error {
	sub := "up"
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		sub, args = args[0], args[1:]
	}
	fs := flag.NewFlagSet("migrate", flag.ExitOnError)
	cfg, err := loadConfig(fs, args)
	if err != nil {
		return err
	}
	switch sub {
	case "up":
		_, err := panel.OpenStorage(cfg)
		if err == nil {
			fmt.Println("database is up to date; schema fingerprint", database.SchemaFingerprint())
		}
		return err
	case "status":
		db, err := database.Open(database.Options{Driver: cfg.Database.Driver, DSN: cfg.Database.DSN})
		if err != nil {
			return err
		}
		var applied []model.SchemaMigration
		db.Order("version").Find(&applied)
		for _, m := range applied {
			fmt.Printf("%4d  %-30s %s\n", m.Version, m.Name, m.AppliedAt.Format("2006-01-02 15:04:05"))
		}
		fmt.Println("model fingerprint:", database.SchemaFingerprint())
		return nil
	}
	return fmt.Errorf("unknown migrate subcommand %q", sub)
}

func backupCmd(args []string) error {
	if len(args) < 1 || args[0] != "create" {
		return fmt.Errorf("usage: mahiru-panel backup create")
	}
	fs := flag.NewFlagSet("backup", flag.ExitOnError)
	cfg, err := loadConfig(fs, args[1:])
	if err != nil {
		return err
	}
	db, err := panel.OpenStorage(cfg)
	if err != nil {
		return err
	}
	p, err := database.BackupSQLite(db, cfg.DataDir, "manual")
	if err != nil {
		return err
	}
	if p == "" {
		return fmt.Errorf("CLI backup supports SQLite only; use the web backup module or pg_dump for PostgreSQL")
	}
	fmt.Println("backup written to", p)
	return nil
}
