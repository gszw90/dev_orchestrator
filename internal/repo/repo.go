// Package repo is the only place that touches the database; it speaks dto to callers.
package repo

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	_ "modernc.org/sqlite"

	"dev_orchestrator/internal/config"
	"dev_orchestrator/internal/ent"
	_ "dev_orchestrator/internal/ent/runtime" // registers schema defaults, hooks and interceptors
	"dev_orchestrator/internal/enum"
)

var (
	// ErrNotFound means the requested row does not exist.
	ErrNotFound = errors.New("not found")
	// ErrDuplicate means a unique constraint rejected the write.
	ErrDuplicate = errors.New("duplicate")
)

// Repo wraps the ent client.
type Repo struct{ db *ent.Client }

// Open connects to the database of cfg.Driver and applies the schema.
func Open(ctx context.Context, cfg config.DB) (*Repo, error) {
	drv, err := driver(cfg)
	if err != nil {
		return nil, err
	}
	client := ent.NewClient(ent.Driver(drv))
	if err := client.Schema.Create(ctx); err != nil {
		client.Close()
		return nil, fmt.Errorf("migrate db: %w", err)
	}
	return &Repo{db: client}, nil
}

// driver opens the ent driver for cfg.Driver. Adding mysql or postgres means a case here
// with its sql driver import and connection settings; config validation must accept it too.
func driver(cfg config.DB) (*entsql.Driver, error) {
	switch cfg.Driver {
	case enum.DriverSQLite:
		return openSQLite(cfg.DSN)
	}
	return nil, fmt.Errorf("db driver %q not supported", cfg.Driver)
}

// openSQLite opens the SQLite file at path, creating its directory.
func openSQLite(path string) (*entsql.Driver, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, fmt.Errorf("create data dir: %w", err)
	}
	q := url.Values{"_pragma": {"foreign_keys(1)", "journal_mode(WAL)", "busy_timeout(5000)"}}
	db, err := sql.Open("sqlite", "file:"+path+"?"+q.Encode())
	if err != nil {
		return nil, fmt.Errorf("open db: %w", err)
	}
	// One connection serializes writers; SQLite cannot upgrade concurrent read txs to writes safely.
	db.SetMaxOpenConns(1)
	return entsql.OpenDB(dialect.SQLite, db), nil
}

// Close closes the database.
func (r *Repo) Close() error { return r.db.Close() }

// Tx runs fn in a transaction carried by ctx; every Repo call made with that ctx joins it.
// It commits only if fn succeeds.
func (r *Repo) Tx(ctx context.Context, fn func(ctx context.Context) error) error {
	if ent.TxFromContext(ctx) != nil {
		return fn(ctx)
	}
	tx, err := r.db.Tx(ctx)
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	if err := fn(ent.NewTxContext(ctx, tx)); err != nil {
		_ = tx.Rollback()
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit tx: %w", err)
	}
	return nil
}

// client returns the transaction client of ctx, if any: with a single connection,
// using the plain client inside a transaction would deadlock.
func (r *Repo) client(ctx context.Context) *ent.Client {
	if tx := ent.TxFromContext(ctx); tx != nil {
		return tx.Client()
	}
	return r.db
}

// wrap maps ent errors onto ErrNotFound / ErrDuplicate, keeping the original message.
func wrap(err error) error {
	switch {
	case err == nil:
		return nil
	case ent.IsNotFound(err):
		return fmt.Errorf("%w: %w", ErrNotFound, err)
	case ent.IsConstraintError(err):
		return fmt.Errorf("%w: %w", ErrDuplicate, err)
	}
	return err
}
