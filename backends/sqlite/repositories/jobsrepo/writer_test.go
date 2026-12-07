package jobsrepo_test

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"strings"
	"testing"
	"time"

	"github.com/assurrussa/outbox/backends/sqlite/repositories/jobsrepo"
)

func TestJobWriterRequiresExecutor(t *testing.T) {
	w, err := jobsrepo.NewJobWriter("media_jobs")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Put(t.Context(), nil, "media.finish", "payload", time.Now()); err == nil {
		t.Fatal("missing transaction executor accepted")
	}
}

func TestJobWriterUsesConfiguredTransactionExecutor(t *testing.T) {
	w, err := jobsrepo.NewJobWriter("media_jobs")
	if err != nil {
		t.Fatal(err)
	}
	called := false
	exec := func(_ context.Context, stmt string, args ...any) (sql.Result, error) {
		called = true
		if !strings.HasPrefix(stmt, "INSERT INTO ") || !strings.Contains(stmt, "media_jobs") || len(args) != 8 ||
			args[2] != "media.finish" || args[4] != "payload" {
			t.Fatalf("unexpected stage call: %s %#v", stmt, args)
		}
		return driver.RowsAffected(1), nil
	}
	if _, err := w.Put(t.Context(), exec, "media.finish", "payload", time.Now()); err != nil || !called {
		t.Fatalf("execution=%t, error=%v", called, err)
	}
}
