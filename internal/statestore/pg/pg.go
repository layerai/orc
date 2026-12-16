// Package pg keeps the state as a row in a PostgreSQL table.
//
// Each state is one row of <schema>.states, keyed by the store's key, with a
// version that every write increments. A write updates the row only while
// its version is still the one the writer read, so Postgres's own row lock
// settles two writers racing for it. The store holds no lock between
// statements and prepares no statements, so it works through PgBouncer in
// transaction mode.
//
// The connection comes from conn_str, else PG_CONN_STR, else the libpq
// environment (PGHOST, PGUSER, PGDATABASE and the rest). A password belongs
// in PGPASSWORD or ~/.pgpass, never in project.yaml.
package pg

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/layerai/orc/internal/state"
)

// EnvConnString holds the connection string when the settings name none; it
// may carry a password.
const EnvConnString = "PG_CONN_STR"

// DefaultSchema is the schema the states table lives in by default.
const DefaultSchema = "orc_state"

// createLock serializes creating the schema and table, which Postgres does
// not make safe for two sessions at once even with IF NOT EXISTS.
const createLock = 0x6f72635f7374 // "orc_st"

var (
	identPattern    = regexp.MustCompile(`^[a-z_][a-z0-9_]{0,62}$`)
	keywordPassword = regexp.MustCompile(`(^|\s)password\s*=`)
)

// Config is the pg store's settings in project.yaml.
type Config struct {
	// ConnString is a connection string without a password.
	ConnString string `yaml:"conn_str"`

	// Schema holds the states table; orc_state by default.
	Schema string `yaml:"schema"`

	// Key names this project's row.
	Key string `yaml:"key"`

	// SkipTableCreation leaves creating the schema and table to an
	// administrator, for a role that may not create them.
	SkipTableCreation bool `yaml:"skip_table_creation"`
}

// Validate checks the settings and fills in the default schema.
func (c *Config) Validate() error {
	if c.Schema == "" {
		c.Schema = DefaultSchema
	}

	switch {
	case c.Key == "":
		return fmt.Errorf("key is required: the name of this project's state, such as frostfall")
	case !identPattern.MatchString(c.Schema):
		return fmt.Errorf("schema %q must be lowercase letters, digits and _", c.Schema)
	case hasPassword(c.ConnString):
		return fmt.Errorf("conn_str must not hold a password; set PGPASSWORD, use ~/.pgpass, or put the whole string in %s", EnvConnString)
	}

	return nil
}

func hasPassword(conn string) bool {
	if strings.HasPrefix(conn, "postgres://") || strings.HasPrefix(conn, "postgresql://") {
		u, err := url.Parse(conn)
		if err != nil {
			return true
		}
		_, set := u.User.Password()
		return set || u.Query().Has("password")
	}

	return keywordPassword.MatchString(conn)
}

// Store keeps the state in one row.
type Store struct {
	cfg   Config
	pool  *pgxpool.Pool
	table string
}

// Open connects, and creates the schema and table unless the settings skip
// it.
func Open(ctx context.Context, c *Config) (*Store, error) {
	conn := c.ConnString
	if conn == "" {
		conn = os.Getenv(EnvConnString)
	}

	cfg, err := pgxpool.ParseConfig(conn)
	if err != nil {
		return nil, fmt.Errorf("the connection string: %w", err)
	}
	cfg.MaxConns = 2
	cfg.ConnConfig.DefaultQueryExecMode = pgx.QueryExecModeSimpleProtocol

	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, err
	}

	s := &Store{cfg: *c, pool: pool, table: pgx.Identifier{c.Schema, "states"}.Sanitize()}
	if !c.SkipTableCreation {
		if err := s.create(ctx); err != nil {
			pool.Close()
			return nil, fmt.Errorf("creating %s: %w", s.table, err)
		}
	}

	return s, nil
}

// create makes the schema and table when they are missing. It checks first,
// so a role that may not create them still works once they exist.
func (s *Store) create(ctx context.Context) error {
	var exists bool
	if err := s.pool.QueryRow(ctx, "SELECT to_regclass($1) IS NOT NULL", s.table).Scan(&exists); err != nil {
		return err
	}
	if exists {
		return nil
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	for _, sql := range []string{
		fmt.Sprintf("SELECT pg_advisory_xact_lock(%d)", createLock),
		"CREATE SCHEMA IF NOT EXISTS " + pgx.Identifier{s.cfg.Schema}.Sanitize(),
		"CREATE TABLE IF NOT EXISTS " + s.table + " (key text PRIMARY KEY, data bytea NOT NULL, version bigint NOT NULL)",
	} {
		if _, err := tx.Exec(ctx, sql); err != nil {
			return err
		}
	}

	return tx.Commit(ctx)
}

// Close releases the store's connections.
func (s *Store) Close() {
	s.pool.Close()
}

func (s *Store) String() string {
	return "pg:" + s.cfg.Schema + ".states/" + s.cfg.Key
}

func (s *Store) Read(ctx context.Context) ([]byte, string, error) {
	var data []byte
	var version int64

	err := s.pool.QueryRow(ctx, "SELECT data, version FROM "+s.table+" WHERE key = $1", s.cfg.Key).Scan(&data, &version)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, "", nil
	}
	if err != nil {
		return nil, "", fmt.Errorf("reading %s: %w", s, err)
	}
	if data == nil {
		data = []byte{}
	}

	return data, strconv.FormatInt(version, 10), nil
}

func (s *Store) Write(ctx context.Context, data []byte, version string) (string, error) {
	var row pgx.Row
	if version == "" {
		row = s.pool.QueryRow(ctx, "INSERT INTO "+s.table+" (key, data, version) VALUES ($1, $2, 1) ON CONFLICT (key) DO NOTHING RETURNING version", s.cfg.Key, data)
	} else {
		v, err := strconv.ParseInt(version, 10, 64)
		if err != nil {
			return "", state.ErrConflict
		}
		row = s.pool.QueryRow(ctx, "UPDATE "+s.table+" SET data = $2, version = version + 1 WHERE key = $1 AND version = $3 RETURNING version", s.cfg.Key, data, v)
	}

	var next int64
	err := row.Scan(&next)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", state.ErrConflict
	}
	if err != nil {
		return "", fmt.Errorf("writing %s: %w", s, err)
	}

	return strconv.FormatInt(next, 10), nil
}
