package runtime

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	coreoutbox "github.com/assurrussa/outbox/outbox"
	"github.com/assurrussa/outbox/outbox/logger"

	pgsql "github.com/assurrussa/outbox/backends/pgsql"
	"github.com/assurrussa/outbox/backends/pgsql/repositories/jobsfailedrepo"
	"github.com/assurrussa/outbox/backends/pgsql/repositories/jobsrepo"
	"github.com/assurrussa/outbox/backends/pgsql/storage/pgsqlclient"
	"github.com/assurrussa/outbox/backends/pgsql/storage/pgsqlinit"
	pgsqltx "github.com/assurrussa/outbox/backends/pgsql/storage/transaction"
)

type Config struct {
	DSN                  string
	Tables               pgsql.TableNames
	Workers              int
	IdleTime             time.Duration
	ReserveFor           time.Duration
	ReservationBatchSize int
	MinConnectionsCount  int32
	MaxConnectionsCount  int32
	RetryPolicy          coreoutbox.RetryPolicy
	Observer             coreoutbox.Observer
	Logger               logger.Logger
}

type Runtime struct {
	client     pgsql.Client
	service    *coreoutbox.Service
	jobs       *jobsrepo.Repo
	failed     *jobsfailedrepo.Repo
	transactor *pgsqltx.Manager
}

func Open(ctx context.Context, config Config) (*Runtime, error) {
	config.DSN = strings.TrimSpace(config.DSN)
	if config.DSN == "" {
		return nil, errors.New("outbox PostgreSQL DSN is required")
	}
	poolOptions, err := runtimePoolOptions(config.MinConnectionsCount, config.MaxConnectionsCount)
	if err != nil {
		return nil, err
	}
	if config.Logger == nil {
		config.Logger = logger.Default().Named("outbox-postgres-runtime")
	}
	poolOptions = append(poolOptions, pgsqlclient.WithLogger(config.Logger))
	client, err := pgsqlinit.Create(ctx, config.DSN, poolOptions...)
	if err != nil {
		return nil, fmt.Errorf("open outbox PostgreSQL client: %w", err)
	}
	jobs, err := jobsrepo.New(jobsrepo.NewOptions(client).WithTableNames(config.Tables))
	if err != nil {
		_ = client.Close()
		return nil, fmt.Errorf("create outbox jobs repository: %w", err)
	}
	failed, err := jobsfailedrepo.New(jobsfailedrepo.NewOptions(client).WithTableNames(config.Tables))
	if err != nil {
		_ = client.Close()
		return nil, fmt.Errorf("create outbox failed jobs repository: %w", err)
	}
	transactor := pgsqltx.New(client.DB())
	service, err := newService(config, jobs, jobs, failed, transactor)
	if err != nil {
		_ = client.Close()
		return nil, fmt.Errorf("create outbox service: %w", err)
	}
	return &Runtime{client: client, service: service, jobs: jobs, failed: failed, transactor: transactor}, nil
}

func newService(
	config Config,
	jobs coreoutbox.JobsRepository,
	fanout coreoutbox.FanoutJobsRepository,
	failed coreoutbox.JobsFailedRepository,
	transactor coreoutbox.Transactor,
) (*coreoutbox.Service, error) {
	options := []coreoutbox.OptOptionsSetter{
		coreoutbox.WithJobsRepo(jobs),
		coreoutbox.WithJobsFailedRepo(failed),
		coreoutbox.WithTransactor(transactor),
		coreoutbox.WithLogger(config.Logger),
	}
	if fanout != nil {
		options = append(options, coreoutbox.WithFanoutJobsRepo(fanout))
	}
	if config.Workers != 0 {
		options = append(options, coreoutbox.WithWorkers(config.Workers))
	}
	if config.IdleTime != 0 {
		options = append(options, coreoutbox.WithIdleTime(config.IdleTime))
	}
	if config.ReserveFor != 0 {
		options = append(options, coreoutbox.WithReserveFor(config.ReserveFor))
	}
	if config.ReservationBatchSize != 0 {
		options = append(options, coreoutbox.WithReservationBatchSize(config.ReservationBatchSize))
	}
	if config.RetryPolicy != nil {
		options = append(options, coreoutbox.WithRetryPolicy(config.RetryPolicy))
	}
	if config.Observer != nil {
		options = append(options, coreoutbox.WithObserver(config.Observer))
	}
	return coreoutbox.New(options...)
}

func runtimePoolOptions(minConnectionsCount, maxConnectionsCount int32) ([]pgsqlclient.OptPoolOptionsSetter, error) {
	switch {
	case minConnectionsCount == 0 && maxConnectionsCount == 0:
		return nil, nil
	case minConnectionsCount <= 0 || maxConnectionsCount <= 0:
		return nil, errors.New("outbox PostgreSQL min and max connection counts must both be positive or both be zero")
	case minConnectionsCount > maxConnectionsCount:
		return nil, errors.New("outbox PostgreSQL min connections count must not exceed max connections count")
	default:
		return []pgsqlclient.OptPoolOptionsSetter{
			pgsqlclient.WithMinConnectionsCount(minConnectionsCount),
			pgsqlclient.WithMaxConnectionsCount(maxConnectionsCount),
		}, nil
	}
}

func (r *Runtime) Run(ctx context.Context) error { return r.service.Run(ctx) }

func (r *Runtime) Readiness(ctx context.Context) error {
	if err := r.DatabaseReadiness(ctx); err != nil {
		return err
	}
	return r.service.Readiness(ctx)
}

func (r *Runtime) DatabaseReadiness(ctx context.Context) error {
	if r == nil || r.client == nil {
		return errors.New("outbox PostgreSQL runtime is not initialized")
	}
	return r.client.DB().Ping(ctx)
}

func (r *Runtime) BeginDrain() {
	if r != nil && r.service != nil {
		r.service.BeginDrain()
	}
}

func (r *Runtime) Service() *coreoutbox.Service { return r.service }

func (r *Runtime) Client() pgsql.Client { return r.client }

func (r *Runtime) Jobs() *jobsrepo.Repo { return r.jobs }

func (r *Runtime) FailedJobs() *jobsfailedrepo.Repo { return r.failed }

func (r *Runtime) Transactor() *pgsqltx.Manager { return r.transactor }

func (r *Runtime) Close() error {
	if r == nil || r.client == nil {
		return nil
	}
	return r.client.Close()
}
