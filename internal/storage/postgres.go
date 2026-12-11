package storage

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Postgres is the production Store. Each domain's methods live in
// postgres_<domain>.go.
type Postgres struct{ pool *pgxpool.Pool }

var _ Store = (*Postgres)(nil)

// ErrDatabaseURL reports an unparsable connection string. The driver's own
// parse error is dropped because it can quote the password.
var ErrDatabaseURL = errors.New("storage: the database URL is not a valid PostgreSQL connection string")

// OpenPostgres connects, checks the connection and applies pending migrations.
func OpenPostgres(ctx context.Context, url string) (*Postgres, error) {
	config, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, ErrDatabaseURL
	}
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		return nil, err
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("storage: connect: %w", err)
	}
	if err := migrate(ctx, pool); err != nil {
		pool.Close()
		return nil, err
	}
	return &Postgres{pool: pool}, nil
}

// Close closes the pool.
func (p *Postgres) Close() { p.pool.Close() }

// Pool exposes the connection pool to tests and maintenance tools.
func (p *Postgres) Pool() *pgxpool.Pool { return p.pool }

// uniqueViolation reports a unique-constraint error and its constraint name.
func uniqueViolation(err error) (string, bool) {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		return pgErr.ConstraintName, true
	}
	return "", false
}
