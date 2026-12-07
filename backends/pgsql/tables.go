package pgsql

import (
	"fmt"
	"regexp"
)

// TableNames selects the PostgreSQL relations within the client's search path.
// Empty fields retain the backend's historic table names.
type TableNames struct {
	Jobs, FailedJobs, Idempotency, Replays string
}

var (
	tableNames = TableNames{"jobs", "jobs_failed", "outbox_job_idempotency_keys", "outbox_job_replays"}
	identifier = regexp.MustCompile(`^[a-z_][a-z0-9_]{0,62}$`)
)

// ResolveTableNames fills the default names and rejects ambiguous or unsafe layouts.
func ResolveTableNames(names TableNames) (TableNames, error) {
	fields := []*string{&names.Jobs, &names.FailedJobs, &names.Idempotency, &names.Replays}
	defaults := []string{tableNames.Jobs, tableNames.FailedJobs, tableNames.Idempotency, tableNames.Replays}
	seen := make(map[string]bool, len(fields))
	for _, reserved := range []string{
		"input", "key_row", "key_rows", "inserted_job", "inserted_jobs", "candidates",
		"ranked", "selected", "updated", "requested", "owned", "deleted", "excluded", "registry", "j", "f",
	} {
		seen[reserved] = true
	}
	for i, field := range fields {
		if *field == "" {
			*field = defaults[i]
		}
		if !identifier.MatchString(*field) || seen[*field] {
			return TableNames{}, fmt.Errorf("invalid or duplicate PostgreSQL Outbox table name %q", *field)
		}
		seen[*field] = true
	}
	return names, nil
}
