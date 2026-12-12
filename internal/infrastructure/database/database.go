// Package database opens ward's PostgreSQL database and migrates it.
package database

import (
	"database/sql"
	"errors"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/luminyra/cask"
)

// OpenPool opens a pgx connection pool. It does not connect until first use.
func OpenPool(url string) (*sql.DB, error) {
	pool, err := sql.Open("pgx", url)
	if err != nil {
		// The error can quote the URL, which holds the password.
		return nil, errors.New("database: cannot open the connection pool")
	}
	return pool, nil
}

// New wraps a pool for cask.
func New(pool *sql.DB) (*cask.DB, error) {
	return cask.New(pool, cask.Config{Dialect: cask.Postgres})
}
