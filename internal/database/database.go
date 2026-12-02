// Package database opens the database, installs GORM callbacks and runs
// migrations.
package database

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"mahiru/internal/model"
	"mahiru/pkg/id"
)

// Options configure Open.
type Options struct {
	Driver string
	DSN    string
	Debug  bool
}

// Open connects to the database and installs callbacks.
func Open(o Options) (*gorm.DB, error) {
	gcfg := &gorm.Config{
		Logger:                                   newLogger(o.Debug),
		NowFunc:                                  func() time.Time { return time.Now().UTC() },
		DisableForeignKeyConstraintWhenMigrating: true,
		TranslateError:                           true,
	}
	var dial gorm.Dialector
	switch o.Driver {
	case "sqlite":
		if err := os.MkdirAll(filepath.Dir(o.DSN), 0o700); err != nil {
			return nil, err
		}
		dial = sqlite.Open(sqliteDSN(o.DSN))
	case "postgres":
		dial = postgres.Open(o.DSN)
	default:
		return nil, fmt.Errorf("database: unsupported driver %q", o.Driver)
	}
	db, err := gorm.Open(dial, gcfg)
	if err != nil {
		return nil, err
	}
	sqlDB, err := db.DB()
	if err != nil {
		return nil, err
	}
	if o.Driver == "sqlite" {
		// WAL allows concurrent readers; writers are serialised by SQLite.
		// Transactions use BEGIN IMMEDIATE (see DSN) so busy_timeout applies.
		sqlDB.SetMaxOpenConns(8)
		sqlDB.SetMaxIdleConns(4)
	} else {
		sqlDB.SetMaxOpenConns(20)
		sqlDB.SetMaxIdleConns(5)
	}
	sqlDB.SetConnMaxIdleTime(5 * time.Minute)
	if err := registerCallbacks(db); err != nil {
		return nil, err
	}
	return db, nil
}

func sqliteDSN(path string) string {
	p := filepath.ToSlash(path)
	if strings.Contains(p, "?") {
		return p
	}
	return p + "?_pragma=journal_mode(WAL)&_pragma=busy_timeout(10000)&_pragma=foreign_keys(1)" +
		"&_pragma=synchronous(NORMAL)&_pragma=temp_store(MEMORY)&_txlock=immediate"
}

// registerCallbacks assigns prefixed IDs before create.
func registerCallbacks(db *gorm.DB) error {
	return db.Callback().Create().Before("gorm:create").Register("mahiru:assign_id", func(tx *gorm.DB) {
		if tx.Statement.Schema == nil {
			return
		}
		f := tx.Statement.Schema.LookUpField("ID")
		if f == nil || f.FieldType.Kind() != reflect.String {
			return
		}
		assign := func(rv reflect.Value) {
			for rv.Kind() == reflect.Pointer {
				rv = rv.Elem()
			}
			if !rv.IsValid() {
				return
			}
			pref, ok := rv.Addr().Interface().(model.IDPrefixer)
			if !ok {
				return
			}
			if v, zero := f.ValueOf(tx.Statement.Context, rv); zero || v == "" {
				_ = f.Set(tx.Statement.Context, rv, id.New(pref.IDPrefix()))
			}
		}
		rv := tx.Statement.ReflectValue
		switch rv.Kind() {
		case reflect.Slice, reflect.Array:
			for i := 0; i < rv.Len(); i++ {
				assign(rv.Index(i))
			}
		case reflect.Struct:
			assign(rv)
		}
	})
}

type slogLogger struct {
	level logger.LogLevel
}

func newLogger(debug bool) logger.Interface {
	l := logger.Warn
	if debug {
		l = logger.Info
	}
	return &slogLogger{level: l}
}

func (l *slogLogger) LogMode(lv logger.LogLevel) logger.Interface { return &slogLogger{level: lv} }
func (l *slogLogger) Info(ctx context.Context, s string, a ...any) {
	if l.level >= logger.Info {
		slog.InfoContext(ctx, fmt.Sprintf(s, a...), "component", "db")
	}
}
func (l *slogLogger) Warn(ctx context.Context, s string, a ...any) {
	if l.level >= logger.Warn {
		slog.WarnContext(ctx, fmt.Sprintf(s, a...), "component", "db")
	}
}
func (l *slogLogger) Error(ctx context.Context, s string, a ...any) {
	if l.level >= logger.Error {
		slog.ErrorContext(ctx, fmt.Sprintf(s, a...), "component", "db")
	}
}
func (l *slogLogger) Trace(ctx context.Context, begin time.Time, fc func() (string, int64), err error) {
	if l.level < logger.Warn {
		return
	}
	elapsed := time.Since(begin)
	if err != nil && !model.IsNotFound(err) && l.level >= logger.Error {
		sql, _ := fc()
		slog.ErrorContext(ctx, "sql error", "component", "db", "err", err, "elapsed", elapsed, "sql", truncate(sql, 300))
		return
	}
	if elapsed > 500*time.Millisecond {
		sql, rows := fc()
		slog.WarnContext(ctx, "slow sql", "component", "db", "elapsed", elapsed, "rows", rows, "sql", truncate(sql, 300))
		return
	}
	if l.level >= logger.Info {
		sql, rows := fc()
		slog.DebugContext(ctx, "sql", "component", "db", "elapsed", elapsed, "rows", rows, "sql", truncate(sql, 300))
	}
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
