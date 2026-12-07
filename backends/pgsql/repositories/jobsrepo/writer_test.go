package jobsrepo_test

import (
	"context"
	"database/sql"
	"testing"
	"time"

	pgsql "github.com/assurrussa/outbox/backends/pgsql"
	"github.com/assurrussa/outbox/backends/pgsql/repositories/jobsrepo"
)

func TestJobWriterRequiresExecutor(t *testing.T) {
	w, err := jobsrepo.NewJobWriter(pgsql.TableNames{Jobs: "media_jobs"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Put(t.Context(), nil, "media.finish", "payload", time.Now()); err == nil {
		t.Fatal("missing transaction executor accepted")
	}
}

func TestJobWriterRejectsMissingRowHandle(t *testing.T) {
	w, err := jobsrepo.NewJobWriter(pgsql.TableNames{Jobs: "media_jobs"})
	if err != nil {
		t.Fatal(err)
	}
	missing := func(context.Context, string, ...any) *sql.Row { return nil }
	if _, err := w.Put(t.Context(), missing, "media.finish", "payload", time.Now()); err == nil {
		t.Fatal("missing row handle accepted")
	}
}
