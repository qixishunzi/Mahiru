package database

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"mahiru/internal/model"
)

// Migration is a versioned data migration executed in a transaction.
type Migration struct {
	Version int
	Name    string
	Up      func(tx *gorm.DB) error
	// Vacuum: the migration deletes much; SQLite gives the space back to
	// the disk afterwards (VACUUM, outside the transaction)
	Vacuum bool
}

// migrations are applied in order after the schema has been synchronised.
var migrations = []Migration{
	{Version: 1, Name: "initial", Up: func(tx *gorm.DB) error { return nil }},
	{Version: 2, Name: "chinese-names", Up: zhNames},
	// the same pass again for panels that ran 2 before it learnt the old "is not installed" alert text (it is idempotent)
	{Version: 3, Name: "chinese-names-2", Up: zhNames},
	// and once more for config revisions written with English reasons before the generators were translated
	{Version: 4, Name: "chinese-names-3", Up: zhNames},
	// and for the "unbilled: …" usage notes that the ledger wrote in English until now
	{Version: 5, Name: "chinese-names-4", Up: zhNames},
	// and for the English remark that nodes made from external nodes carried
	{Version: 6, Name: "chinese-names-5", Up: zhNames},
	// the default template's service groups list the nodes too
	{Version: 7, Name: "service-groups-list-nodes", Up: serviceGroupsListNodes},
	// sizes are written KB / MB / GB (no "i")
	{Version: 8, Name: "byte-units", Up: byteUnits},
	// traffic statistics are kept 30 days by default
	{Version: 9, Name: "traffic-retain-30", Up: trafficRetain30},
	// REALITY nodes made before the guard existed get it switched on
	{Version: 10, Name: "reality-guard-on", Up: realityGuardOn},
	// deleting a node or server now takes what only existed for it along;
	// what earlier deletes left behind goes too
	{Version: 11, Name: "remove-orphans", Up: removeOrphans},
	// daily traffic counters on the panel's calendar days (site time zone),
	// rebuilt from the hourly ones
	{Version: 12, Name: "local-days", Up: localDays},
	// rules made from the AI / 流媒体分流 quick rules get the services added since (TikTok …)
	{Version: 13, Name: "quick-rule-sites", Up: quickRuleSites},
	// quick rules: sites their geosite lists miss, 屏蔽回国 / 屏蔽内网 by name too,
	// narrower rules above wider ones (AI / 流媒体 above 防止送中)
	{Version: 14, Name: "quick-rule-leaks", Up: quickRuleLeaks},
	// the ledger's usage rows: one per hour instead of one per traffic batch
	{Version: 15, Name: "ledger-hourly", Up: ledgerHourly, Vacuum: true},
}

const fingerprintKey = "schema.fingerprint"

// SchemaFingerprint hashes the shape of every model (names, types, tags).
// When it changes, the additive schema sync runs (after a backup).
func SchemaFingerprint() string {
	h := sha256.New()
	for _, m := range model.All() {
		writeType(h, reflect.TypeOf(m).Elem(), map[reflect.Type]bool{})
	}
	return hex.EncodeToString(h.Sum(nil))[:32]
}

func writeType(h interface{ Write([]byte) (int, error) }, t reflect.Type, seen map[reflect.Type]bool) {
	if seen[t] {
		return
	}
	seen[t] = true
	fmt.Fprintf(h, "T:%s{", t.String())
	if t.Kind() == reflect.Struct {
		for i := 0; i < t.NumField(); i++ {
			f := t.Field(i)
			fmt.Fprintf(h, "%s %s %q;", f.Name, f.Type.String(), f.Tag.Get("gorm"))
			if f.Anonymous && f.Type.Kind() == reflect.Struct {
				writeType(h, f.Type, seen)
			}
		}
	}
	fmt.Fprint(h, "}")
}

// Migrate synchronises the schema and applies pending versioned migrations.
// For SQLite a consistent backup is taken before any change.
func Migrate(db *gorm.DB, dataDir string) error {
	if err := db.AutoMigrate(&model.SchemaMigration{}, &model.SystemSetting{}); err != nil {
		return fmt.Errorf("migrate bootstrap: %w", err)
	}
	fp := SchemaFingerprint()
	var cur model.SystemSetting
	err := db.Where("key = ?", fingerprintKey).Take(&cur).Error
	stored, _ := cur.Value.V.(string)
	pending, err2 := PendingMigrations(db)
	if err2 != nil {
		return err2
	}
	needSync := err != nil || stored != fp
	if !needSync && len(pending) == 0 {
		return nil
	}
	if stored != "" || hasUserTables(db) {
		if p, err := BackupSQLite(db, dataDir, "pre-migrate"); err != nil {
			return fmt.Errorf("pre-migration backup failed: %w", err)
		} else if p != "" {
			slog.Info("pre-migration backup written", "path", p)
		}
	}
	if needSync {
		slog.Info("synchronising database schema", "fingerprint", fp)
		if err := db.AutoMigrate(model.All()...); err != nil {
			return fmt.Errorf("schema sync: %w", err)
		}
		if err := db.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "key"}}, DoUpdates: clause.AssignmentColumns([]string{"value", "updated_at"})}).
			Create(&model.SystemSetting{Key: fingerprintKey, Value: model.J[any](fp), UpdatedAt: time.Now().UTC()}).Error; err != nil {
			return err
		}
	}
	for _, m := range pending {
		slog.Info("applying migration", "version", m.Version, "name", m.Name)
		if err := db.Transaction(func(tx *gorm.DB) error {
			if err := m.Up(tx); err != nil {
				return err
			}
			return tx.Create(&model.SchemaMigration{Version: m.Version, Name: m.Name, AppliedAt: time.Now().UTC()}).Error
		}); err != nil {
			return fmt.Errorf("migration %d (%s): %w", m.Version, m.Name, err)
		}
	}
	for _, m := range pending {
		if m.Vacuum && db.Dialector.Name() == "sqlite" {
			slog.Info("compacting the database file", "after", m.Name)
			if err := db.Exec("VACUUM").Error; err != nil {
				slog.Warn("VACUUM failed; the file keeps its size until the next one", "err", err)
			}
			break
		}
	}
	return nil
}

// PendingMigrations lists migrations not yet applied.
func PendingMigrations(db *gorm.DB) ([]Migration, error) {
	var applied []model.SchemaMigration
	if err := db.Find(&applied).Error; err != nil {
		return nil, err
	}
	done := map[int]bool{}
	for _, a := range applied {
		done[a.Version] = true
	}
	var out []Migration
	for _, m := range migrations {
		if !done[m.Version] {
			out = append(out, m)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Version < out[j].Version })
	return out, nil
}

func hasUserTables(db *gorm.DB) bool {
	return db.Migrator().HasTable(&model.Admin{})
}

// BackupSQLite writes a consistent online copy using VACUUM INTO. Returns ""
// for non-SQLite databases.
func BackupSQLite(db *gorm.DB, dataDir, label string) (string, error) {
	if db.Dialector.Name() != "sqlite" {
		return "", nil
	}
	dir := filepath.Join(dataDir, "backups")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	name := fmt.Sprintf("mahiru-%s-%s.db", label, time.Now().UTC().Format("20060102T150405Z"))
	p := filepath.Join(dir, name)
	// VACUUM INTO does not accept bound parameters; the path is generated here.
	if strings.ContainsAny(p, "'") {
		return "", fmt.Errorf("unsafe backup path")
	}
	if err := db.Exec("VACUUM INTO '" + filepath.ToSlash(p) + "'").Error; err != nil {
		return "", err
	}
	_ = os.Chmod(p, 0o600)
	return p, nil
}
