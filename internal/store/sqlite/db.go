// Package sqlite persists the board in a single SQLite file.
package sqlite

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"runtime"
	"strings"
	"time"

	"github.com/golang-migrate/migrate/v4"
	migratesqlite "github.com/golang-migrate/migrate/v4/database/sqlite"
	"github.com/golang-migrate/migrate/v4/source/iofs"
	_ "modernc.org/sqlite" // registers the "sqlite" driver

	"github.com/rbretschneider/ownership_board/internal/app"
)

//go:embed migrations/*.sql
var migrations embed.FS

// driverName is the database/sql name of the pure-Go SQLite driver.
const driverName = "sqlite"

// DB is the board's database. It implements app.Store.
type DB struct {
	db   *sql.DB
	stop context.CancelFunc
	done chan struct{}
}

// checkpointEvery is how often the background checkpoint copies the WAL back
// into the database file.
const checkpointEvery = 30 * time.Second

// Open opens (creating if needed) the database file at path and applies every
// pending migration. A migration failure aborts, so a bad deploy stops loudly.
func Open(ctx context.Context, path string) (*DB, error) {
	if path == "" {
		return nil, errors.New("sqlite: database path is required")
	}
	if err := migrateFile(path); err != nil {
		return nil, err
	}
	db, err := sql.Open(driverName, dsn(path))
	if err != nil {
		return nil, fmt.Errorf("sqlite: open %s: %w", path, err)
	}
	// Keep connections open between bursts. The default of 2 idle connections made
	// every burst open new ones, each rerunning the DSN pragmas, and reads then
	// failed with SQLITE_BUSY (2026-12-04, vm-ci).
	db.SetMaxIdleConns(maxIdleConns)
	db.SetConnMaxIdleTime(0)
	if err := db.PingContext(ctx); err != nil {
		db.Close()
		return nil, fmt.Errorf("sqlite: ping %s: %w", path, err)
	}
	loop, stop := context.WithCancel(context.Background())
	d := &DB{db: db, stop: stop, done: make(chan struct{})}
	go d.checkpointLoop(loop)
	return d, nil
}

// Close stops the background checkpoint and closes the database.
func (d *DB) Close() error {
	d.stop()
	<-d.done
	return d.db.Close()
}

// checkpointLoop runs passive WAL checkpoints off the request path. With
// SQLite's automatic checkpoint, whichever commit crossed 1000 WAL pages copied
// and synced the WAL inside its write transaction. On a disk busy with CI
// builds that held the write lock for up to 33 s, and other requests failed
// with SQLITE_BUSY (2026-12-04, vm-ci). A passive checkpoint never takes the
// write lock, so writers carry on while it runs.
func (d *DB) checkpointLoop(ctx context.Context) {
	defer close(d.done)
	ticker := time.NewTicker(checkpointEvery)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if _, err := d.db.ExecContext(ctx, "PRAGMA wal_checkpoint(PASSIVE)"); err != nil && ctx.Err() == nil {
				slog.Warn("background WAL checkpoint failed", "error", err)
			}
		}
	}
}

// Ping checks the database answers, for the health endpoint.
func (d *DB) Ping(ctx context.Context) error {
	var one int
	return d.db.QueryRowContext(ctx, "SELECT 1").Scan(&one)
}

// Read implements app.Store. Reads run outside a transaction: every connection
// opens write transactions with BEGIN IMMEDIATE, which would serialise readers.
func (d *DB) Read(ctx context.Context, fn func(app.Repos) error) error {
	return fn(repos{q: d.db})
}

// Write implements app.Store.
func (d *DB) Write(ctx context.Context, fn func(app.Repos) error) error {
	return d.inTx(ctx, func(tx *sql.Tx) error {
		return fn(repos{q: tx})
	})
}

// SQL exposes the handle for adapters in this package's siblings, such as the
// auth store and backups.
func (d *DB) SQL() *sql.DB {
	return d.db
}

// maxIdleConns is how many pooled connections stay open between requests.
const maxIdleConns = 16

// slowTx is how long a write transaction may hold the write lock before it is
// logged. Other writers give up after busyTimeoutMS.
const slowTx = time.Second

func (d *DB) inTx(ctx context.Context, fn func(*sql.Tx) error) error {
	tx, err := d.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("sqlite: begin: %w", err)
	}
	defer logSlowTx(time.Now())
	if err := fn(tx); err != nil {
		if rollbackErr := tx.Rollback(); rollbackErr != nil {
			return errors.Join(err, fmt.Errorf("sqlite: rollback: %w", rollbackErr))
		}
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("sqlite: commit: %w", err)
	}
	return nil
}

// logSlowTx logs a write transaction that held the write lock for longer than
// slowTx, naming the app function that opened it.
func logSlowTx(start time.Time) {
	held := time.Since(start)
	if held < slowTx {
		return
	}
	slog.Warn("slow write transaction", "held_ms", held.Milliseconds(), "caller", txCaller())
}

// txCaller names the first caller outside this package and database/sql.
func txCaller() string {
	pcs := make([]uintptr, 16)
	frames := runtime.CallersFrames(pcs[:runtime.Callers(3, pcs)])
	for {
		frame, more := frames.Next()
		if !isStoreFrame(frame) {
			return frame.Function
		}
		if !more {
			return "unknown"
		}
	}
}

// isStoreFrame reports frames of the runtime, database/sql and this package's
// non-test files.
func isStoreFrame(frame runtime.Frame) bool {
	f := frame.Function
	if f == "" || strings.HasPrefix(f, "runtime.") || strings.HasPrefix(f, "database/sql.") {
		return true
	}
	return strings.Contains(f, "/internal/store/sqlite.") && !strings.HasSuffix(frame.File, "_test.go")
}

// busyTimeoutMS is how long a connection waits for a lock before SQLITE_BUSY.
// While CI builds saturate the disk, a small write transaction can hold the
// lock for over 6 s; with 5 s, waiting requests failed (2026-12-04, vm-ci).
const busyTimeoutMS = 15000

// dsn turns on WAL (readers never block the writer), foreign keys, a busy
// timeout instead of instant SQLITE_BUSY, and BEGIN IMMEDIATE so a transaction
// takes the write lock up front rather than failing to upgrade mid-way.
func dsn(path string) string {
	query := url.Values{}
	query.Add("_pragma", fmt.Sprintf("busy_timeout(%d)", busyTimeoutMS))
	query.Add("_pragma", "journal_mode(WAL)")
	query.Add("_pragma", "foreign_keys(1)")
	query.Add("_pragma", "synchronous(NORMAL)")
	// Commits never checkpoint; checkpointLoop does it in the background.
	query.Add("_pragma", "wal_autocheckpoint(0)")
	query.Add("_txlock", "immediate")
	return "file:" + path + "?" + query.Encode()
}

// migrateFile applies migrations on a dedicated connection that is closed
// before the application pool opens.
func migrateFile(path string) error {
	db, err := sql.Open(driverName, dsn(path))
	if err != nil {
		return fmt.Errorf("sqlite: open for migration: %w", err)
	}
	defer db.Close()
	source, err := iofs.New(migrations, "migrations")
	if err != nil {
		return fmt.Errorf("sqlite: migration source: %w", err)
	}
	driver, err := migratesqlite.WithInstance(db, &migratesqlite.Config{})
	if err != nil {
		return fmt.Errorf("sqlite: migration driver: %w", err)
	}
	migrator, err := migrate.NewWithInstance("iofs", source, driverName, driver)
	if err != nil {
		return fmt.Errorf("sqlite: migrator: %w", err)
	}
	if err := migrator.Up(); err != nil && !errors.Is(err, migrate.ErrNoChange) {
		return fmt.Errorf("sqlite: migrate: %w", err)
	}
	return nil
}
