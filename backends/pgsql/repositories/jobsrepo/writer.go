package jobsrepo

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/Masterminds/squirrel"
	coreoutbox "github.com/assurrussa/outbox/outbox"
	"github.com/assurrussa/outbox/outbox/models"
	querybuilder "github.com/assurrussa/outbox/shared/query_builder"
	"github.com/assurrussa/outbox/shared/types"

	pgsql "github.com/assurrussa/outbox/backends/pgsql"
	"github.com/assurrussa/outbox/backends/pgsql/internal/tables"
)

// JobWriter builds jobs for an externally managed write transaction.
type JobWriter struct{ names pgsql.TableNames }

// NewJobWriter validates the table layout without opening a pool.
func NewJobWriter(names pgsql.TableNames) (*JobWriter, error) {
	resolved, err := pgsql.ResolveTableNames(names)
	if err != nil {
		return nil, err
	}
	return &JobWriter{names: resolved}, nil
}

// Put stages one job using QueryRowContext from the active transaction, not the
// pool. The returned ID is provisional until the transaction commits.
func (w *JobWriter) Put(
	ctx context.Context, queryRow func(context.Context, string, ...any) *sql.Row, name, payload string, availableAt time.Time,
) (coreoutbox.JobID, error) {
	if w == nil || w.names.Jobs == "" || queryRow == nil {
		return types.JobIDNil, errors.New("outbox: transaction executor and jobs table required")
	}
	job, err := versionedJob(name, coreoutbox.DefaultSchemaVersion, payload, availableAt)
	if err != nil {
		return types.JobIDNil, err
	}
	query, args, err := jobInsert(w.names, job).ToSql()
	if err != nil {
		return types.JobIDNil, err
	}
	var id types.JobID
	row := queryRow(ctx, query, args...)
	if row == nil {
		return types.JobIDNil, errors.New("outbox: transaction executor returned no row handle")
	}
	if err := row.Scan(&id); err != nil {
		return types.JobIDNil, fmt.Errorf("stage job in caller transaction: %w", err)
	}
	return id, nil
}

func versionedJob(
	name string, schemaVersion coreoutbox.SchemaVersion, payload string, availableAt time.Time,
) (models.Job, error) {
	capability := coreoutbox.JobCapability{Name: name, SchemaVersion: schemaVersion}
	if err := capability.Validate(); err != nil {
		return models.Job{}, fmt.Errorf("validate capability: %w", err)
	}

	return models.Job{
		ID:            types.NewJobID(),
		Queue:         columnQueue,
		Name:          name,
		SchemaVersion: schemaVersion,
		Payload:       payload,
		Attempts:      0,
		ReservedAt:    sql.NullTime{},
		LeaseToken:    types.LeaseTokenNil,
		AvailableAt:   availableAt.UTC(),
		CreatedAt:     time.Now().UTC(),
	}, nil
}

func jobInsert(names pgsql.TableNames, job models.Job) squirrel.InsertBuilder {
	if job.SchemaVersion <= 0 {
		job.SchemaVersion = coreoutbox.DefaultSchemaVersion
	}

	return querybuilder.BuilderDollar().
		Insert(tables.SQL(names, tableName)).
		Suffix("RETURNING id").
		SetMap(querybuilder.Eq{
			"id":                job.ID,
			columnQueue:         job.Queue,
			"name":              job.Name,
			"schema_version":    job.SchemaVersion,
			"payload":           job.Payload,
			"attempts":          job.Attempts,
			columnReservedAt:    job.ReservedAt,
			columnLeaseToken:    job.LeaseToken,
			"deduplication_key": job.DeduplicationKey,
			columnAvailableAt:   job.AvailableAt,
			"created_at":        job.CreatedAt,
		})
}
