package jobsrepo

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	coreoutbox "github.com/assurrussa/outbox/outbox"
	sharedstrings "github.com/assurrussa/outbox/shared/strings"
	"github.com/assurrussa/outbox/shared/types"

	"github.com/assurrussa/outbox/backends/sqlite/repositories"
)

// JobWriter builds jobs for an externally managed write transaction.
type JobWriter struct{ table string }

// NewJobWriter validates the jobs table name without opening a pool.
func NewJobWriter(table string) (*JobWriter, error) {
	if table == "" {
		table = defaultTableName
	}
	quoted, err := repositories.ValidateAndQuoteTableName(table)
	if err != nil {
		return nil, fmt.Errorf("jobs table: %w", err)
	}
	return &JobWriter{table: quoted}, nil
}

// Put stages one job using ExecContext from the active transaction, not the
// pool. The returned ID is provisional until the transaction commits.
func (w *JobWriter) Put(
	ctx context.Context, exec func(context.Context, string, ...any) (sql.Result, error),
	name, payload string, availableAt time.Time,
) (coreoutbox.JobID, error) {
	if w == nil || w.table == "" || exec == nil {
		return types.JobIDNil, errors.New("outbox: transaction executor and jobs table required")
	}
	return stageJob(ctx, w.table, exec, name, coreoutbox.DefaultSchemaVersion, payload, availableAt)
}

func stageJob(
	ctx context.Context, table string, exec func(context.Context, string, ...any) (sql.Result, error),
	name string, schemaVersion coreoutbox.SchemaVersion, payload string, availableAt time.Time,
) (types.JobID, error) {
	capability := coreoutbox.JobCapability{Name: name, SchemaVersion: schemaVersion}
	if err := capability.Validate(); err != nil {
		return types.JobIDNil, fmt.Errorf("validate capability: %w", err)
	}
	id := types.NewJobID()
	query := sharedstrings.Concate(`INSERT INTO %s (
		id, queue, name, schema_version, payload, attempts, reserved_at,
		lease_token, deduplication_key, available_at, created_at
	) VALUES (?, ?, ?, ?, ?, 0, NULL, ?, NULL, ?, ?);`, table)
	if _, err := exec(
		ctx, query, id, defaultQueue, name, schemaVersion, payload, types.LeaseTokenNil,
		availableAt.UTC().UnixMilli(), time.Now().UTC().UnixMilli(),
	); err != nil {
		return types.JobIDNil, err
	}

	return id, nil
}
