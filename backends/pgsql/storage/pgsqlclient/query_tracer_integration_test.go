//go:build integration

package pgsqlclient_test

import (
	"context"
	"net/url"
	"os"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/require"

	"github.com/assurrussa/outbox/backends/pgsql/storage/pgsqlclient"
)

type traceContextKey struct{}

type traceRecord struct {
	query    string
	request  string
	finished bool
}

type lifecycleTracer struct {
	mu      sync.Mutex
	records []traceRecord
}

type traceIndex struct{}

func (t *lifecycleTracer) TraceQueryStart(ctx context.Context, _ *pgx.Conn, query pgx.TraceQueryStartData) context.Context {
	request, _ := ctx.Value(traceContextKey{}).(string)
	t.mu.Lock()
	defer t.mu.Unlock()
	// Tests record only trusted constant SQL, never values or arbitrary arguments.
	i := len(t.records)
	t.records = append(t.records, traceRecord{query: query.SQL, request: request})
	return context.WithValue(ctx, traceIndex{}, i)
}

func (t *lifecycleTracer) TraceQueryEnd(ctx context.Context, _ *pgx.Conn, _ pgx.TraceQueryEndData) {
	i, ok := ctx.Value(traceIndex{}).(int)
	if !ok {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.records[i].finished = true
}

func (t *lifecycleTracer) matching(query string) []traceRecord {
	t.mu.Lock()
	defer t.mu.Unlock()
	var found []traceRecord
	for _, r := range t.records {
		if r.query == query {
			found = append(found, r)
		}
	}
	return found
}

func TestQueryTracerPostgreSQLLifecycle(t *testing.T) {
	dsn := os.Getenv("OUTBOX_PG_DSN")
	if dsn == "" {
		t.Skip("set OUTBOX_PG_DSN to a disposable PostgreSQL fixture")
	}
	u, err := url.Parse(dsn)
	require.NoError(t, err)
	require.Equal(t, "127.0.0.1", u.Hostname(), "use a loopback PostgreSQL fixture")
	password, _ := u.User.Password()
	const requestLabel = "isolated-request"
	tracer := &lifecycleTracer{}
	ctx := context.WithValue(t.Context(), traceContextKey{}, requestLabel)
	options := pgsqlclient.NewOptions(u.Host, u.User.Username(), password, u.Path[1:],
		pgsqlclient.WithCheck(false), pgsqlclient.WithQueryTracer(tracer))
	client, err := pgsqlclient.NewPool(ctx, options)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, client.Close()) })

	const rowsQuery = "select generate_series(1, 2)"
	rows, err := client.Pool().Query(ctx, rowsQuery)
	require.NoError(t, err)
	defer rows.Close()
	require.Equal(t, []traceRecord{{query: rowsQuery, request: requestLabel}}, tracer.matching(rowsQuery))
	rows.Close()
	require.Equal(t, []traceRecord{{query: rowsQuery, request: requestLabel, finished: true}}, tracer.matching(rowsQuery))

	const rowQuery = "select 42"
	tx, err := client.Pool().Begin(ctx)
	require.NoError(t, err)
	defer func() { _ = tx.Rollback(ctx) }()
	row := tx.QueryRow(ctx, rowQuery)
	require.Equal(t, []traceRecord{{query: rowQuery, request: requestLabel}}, tracer.matching(rowQuery))
	var answer int
	require.NoError(t, row.Scan(&answer))
	require.Equal(t, 42, answer)
	require.NoError(t, tx.Commit(ctx))
	require.Equal(t, []traceRecord{{query: rowQuery, request: requestLabel, finished: true}}, tracer.matching(rowQuery))
}
