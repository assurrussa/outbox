package migrator

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"regexp"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/pressly/goose/v3"

	pgsql "github.com/assurrussa/outbox/backends/pgsql"
	"github.com/assurrussa/outbox/backends/pgsql/internal/tables"
	backendmigrations "github.com/assurrussa/outbox/backends/pgsql/migrations"
)

var (
	ledgerName   = regexp.MustCompile(`^[a-z_][a-z0-9_]{0,62}$`)
	schemaObject = regexp.MustCompile(`\b(?:` +
		`jobs_(?:queue_index|available_at_index|schema_version_positive|capability_claim_index|deduplication_key_unique)|` +
		`jobs_failed_(?:uuid_unique|queue_index|schema_version_positive)|` +
		`outbox_job_idempotency_keys_created_at_index|outbox_job_replays_failed_job_index)\b`)
)

// ApplyEmbeddedLayout applies the embedded PostgreSQL migrations with explicitly
// selected table names and migration history. The caller must serialize
// migration invocations and set a stable search path on every connection. This
// never renames existing data, and it does not change the legacy RunEmbedded.
func ApplyEmbeddedLayout(ctx context.Context, db *sql.DB, selection pgsql.TableNames, ledger string) error {
	if db == nil {
		return errors.New("PostgreSQL Outbox migration requires a connection pool")
	}
	names, err := pgsql.ResolveTableNames(selection)
	if err != nil {
		return err
	}
	defaults, _ := pgsql.ResolveTableNames(pgsql.TableNames{})
	if ledger == "" && names == defaults {
		ledger = goose.DefaultTablename
	}
	if !ledgerName.MatchString(ledger) || (names != defaults && ledger == goose.DefaultTablename) {
		return fmt.Errorf("custom PostgreSQL Outbox layouts require a distinct migration ledger: %q", ledger)
	}
	namesList := []string{names.Jobs, names.FailedJobs, names.Idempotency, names.Replays}
	for _, name := range namesList {
		if name == ledger {
			return fmt.Errorf("PostgreSQL Outbox table %q conflicts with migration ledger", name)
		}
	}
	var schema string
	var schemas int
	const schemaSQL = "select current_schema(), cardinality(current_schemas(false))"
	if err := db.QueryRowContext(ctx, schemaSQL).Scan(&schema, &schemas); err != nil {
		return fmt.Errorf("resolve PostgreSQL Outbox schema: %w", err)
	}
	if schemas != 1 {
		return errors.New("PostgreSQL Outbox layout requires exactly one explicit schema in search_path")
	}
	exists := func(name string) (bool, error) {
		var result bool
		const existsSQL = "select to_regclass(format('%I.%I', $1::text, $2::text)) is not null"
		err := db.QueryRowContext(ctx, existsSQL, schema, name).Scan(&result)
		return result, err
	}
	hasLedger, err := exists(ledger)
	if err != nil {
		return err
	}
	if !hasLedger {
		if err := requireLayoutTables(namesList, ledger, false, exists); err != nil {
			return err
		}
	}
	if names != defaults || ledger != goose.DefaultTablename {
		if err := bindLayout(ctx, db, schema, ledger, names, hasLedger, exists); err != nil {
			return err
		}
	}
	source := fs.FS(backendmigrations.FS)
	if names != defaults {
		source = layoutFS{source: source, names: names}
	}
	provider, err := goose.NewProvider(
		goose.DialectPostgres, db, source, goose.WithTableName(ledger), goose.WithDisableGlobalRegistry(true),
	)
	if err != nil {
		return err
	}
	if _, err := provider.Up(ctx); err != nil {
		return err
	}
	return requireLayoutTables(namesList, ledger, true, exists)
}

func requireLayoutTables(names []string, ledger string, wantPresent bool, exists func(string) (bool, error)) error {
	for _, name := range names {
		present, err := exists(name)
		if err != nil {
			return err
		}
		if present && !wantPresent {
			return fmt.Errorf("PostgreSQL Outbox table %q already exists without its migration ledger %q", name, ledger)
		}
		if !present && wantPresent {
			return fmt.Errorf("migration ledger %q does not match PostgreSQL Outbox table %q", ledger, name)
		}
	}
	return nil
}

// bindLayout records a pending layout before applying Goose migrations so an
// interrupted upgrade can be retried, and prevents reusing a version history
// for different names even if all the new targets already exist.
func bindLayout(
	ctx context.Context, db *sql.DB, schema, ledger string, names pgsql.TableNames,
	hasLedger bool, exists func(string) (bool, error),
) error {
	key := sha256.Sum256([]byte(ledger))
	meta := fmt.Sprintf("outbox_layout_%x", key[:12])
	found, err := exists(meta)
	if err != nil {
		return err
	}
	if hasLedger && !found {
		return fmt.Errorf("migration ledger %q has no PostgreSQL Outbox layout record", ledger)
	}
	if names.Jobs == meta || names.FailedJobs == meta || names.Idempotency == meta || names.Replays == meta || ledger == meta {
		return errors.New("PostgreSQL Outbox layout record conflicts with a configured name")
	}
	table := pgx.Identifier{schema, meta}.Sanitize()
	sum := sha256.Sum256([]byte(fmt.Sprintf("%+v", names)))
	want := hex.EncodeToString(sum[:])
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if !found {
		if _, err := tx.ExecContext(ctx, "create table if not exists "+table+
			" (id smallint primary key check (id = 1), layout text not null)"); err != nil {
			return err
		}
		// Identifiers cannot be SQL parameters; pgx sanitizes the schema and derived table above.
		//nolint:gosec // Only the quoted identifier is concatenated; the layout remains a SQL parameter.
		insert := "insert into " + table + " (id, layout) values (1, $1) on conflict do nothing"
		if _, err := tx.ExecContext(ctx, insert, want); err != nil {
			return err
		}
	}
	var current string
	if err := tx.QueryRowContext(ctx, "select layout from "+table+" where id=1").Scan(&current); err != nil {
		return err
	}
	if current != want {
		return fmt.Errorf("migration ledger %q belongs to a different PostgreSQL Outbox layout", ledger)
	}
	return tx.Commit()
}

type layoutFS struct {
	source fs.FS
	names  pgsql.TableNames
}

func (m layoutFS) Open(path string) (fs.File, error) {
	f, err := m.source.Open(path)
	if err != nil || !strings.HasSuffix(path, ".sql") {
		return f, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	src, err := io.ReadAll(f)
	if err != nil {
		return nil, err
	}
	sql := schemaObject.ReplaceAllStringFunc(string(src), func(name string) string {
		sum := sha256.Sum256([]byte(fmt.Sprintf("%+v:%s", m.names, name)))
		return fmt.Sprintf("outbox_obj_%x", sum[:12])
	})
	return &layoutFile{Reader: bytes.NewReader([]byte(tables.SQL(m.names, sql))), info: info}, nil
}

type layoutFile struct {
	*bytes.Reader
	info fs.FileInfo
}

func (f *layoutFile) Stat() (fs.FileInfo, error) { return f.info, nil }
func (*layoutFile) Close() error                 { return nil }
