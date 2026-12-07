package jobsrepo

import (
	"errors"
	"fmt"

	coreoutbox "github.com/assurrussa/outbox/outbox"

	pgsql "github.com/assurrussa/outbox/backends/pgsql"
)

type Options struct {
	pgsql  pgsql.Client
	tables pgsql.TableNames
}

var (
	_ coreoutbox.JobsRepository              = (*Repo)(nil)
	_ coreoutbox.JobsStatRepository          = (*Repo)(nil)
	_ coreoutbox.FanoutJobsRepository        = (*Repo)(nil)
	_ coreoutbox.UniqueJobsRepository        = (*Repo)(nil)
	_ coreoutbox.UniqueBatchJobsRepository   = (*Repo)(nil)
	_ coreoutbox.BatchJobsRepository         = (*Repo)(nil)
	_ coreoutbox.BoundedBatchJobsRepository  = (*Repo)(nil)
	_ coreoutbox.DeferJobsRepository         = (*Repo)(nil)
	_ coreoutbox.FanoutMaintenanceRepository = (*Repo)(nil)
)

func NewOptions(pgsql pgsql.Client) Options {
	return Options{pgsql: pgsql}
}

// WithTableNames selects the same layout used by migrations and the other repositories.
func (o Options) WithTableNames(names pgsql.TableNames) Options {
	o.tables = names
	return o
}

type Repo struct {
	Options
}

func Must(opts Options) *Repo {
	repo, err := New(opts)
	if err != nil {
		panic(fmt.Errorf("fatal user repo: %w", err))
	}

	return repo
}

func New(opts Options) (*Repo, error) {
	if opts.pgsql == nil {
		return nil, errors.New("pgsql client is required")
	}

	names, err := pgsql.ResolveTableNames(opts.tables)
	if err != nil {
		return nil, err
	}
	opts.tables = names
	return &Repo{opts}, nil
}
