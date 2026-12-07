package tables

import (
	pgsql "github.com/assurrussa/outbox/backends/pgsql"
	"github.com/jackc/pgx/v5"
	"regexp"
)

var token = regexp.MustCompile(`\b(jobs|jobs_failed|outbox_job_idempotency_keys|outbox_job_replays)\b`)

var defaults, _ = pgsql.ResolveTableNames(pgsql.TableNames{})

func SQL(n pgsql.TableNames, statement string) string {
	if n == defaults || n == (pgsql.TableNames{}) {
		return statement
	}
	return token.ReplaceAllStringFunc(statement, func(token string) string {
		var name string
		switch token {
		case "jobs":
			name = n.Jobs
		case "jobs_failed":
			name = n.FailedJobs
		case "outbox_job_idempotency_keys":
			name = n.Idempotency
		default:
			name = n.Replays
		}
		return pgx.Identifier{name}.Sanitize()
	})
}
