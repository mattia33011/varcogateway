// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package database

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
)

const (
	// connectTimeout bounds a new connection to PostgreSQL.
	connectTimeout = 5 * time.Second
	// failureRest is Database.rest for PostgreSQL.
	failureRest = 2 * time.Second
	// maxConnections is for each replica. A lock holds one for as long as the
	// change it protects.
	maxConnections     = 10
	maxIdleConnections = 3
	idleTime           = 5 * time.Minute
	// migrationLock is the number of the lock of the migrations.
	migrationLock = 0x766172636f // "varco"
	// migrationHeld is how long the server keeps that lock for a replica that says
	// nothing: one whose machine is gone would keep the others waiting for hours.
	migrationHeld = "5min"
)

// PostgreSQL says where the PostgreSQL that the replicas share is, and how Varco
// signs in to it. Its user makes the tables: it owns the database.
type PostgreSQL struct {
	// Address is host:port.
	Address  string
	Database string
	Username string
	// PasswordFile is read at every connection, so that a password that is changed
	// needs no restart. Empty for a server that asks for none.
	PasswordFile string
	// TLS asks for a certificate that the authorities of the system, or those of
	// CAFile, vouch for, with the name of Address.
	TLS    bool
	CAFile string
}

// NewPostgreSQL prepares the database without contacting the server.
func NewPostgreSQL(p PostgreSQL, logger *slog.Logger) *Database {
	return &Database{name: "postgresql://" + p.Address + "/" + p.Database, logger: logger, rest: failureRest,
		open: func(ctx context.Context) (*sql.DB, error) {
			db, err := OpenPostgreSQL(ctx, p)
			if err != nil {
				return nil, err
			}
			if err := migratePostgreSQL(ctx, db); err != nil {
				return nil, errors.Join(fmt.Errorf("migrate: %w", err), db.Close())
			}
			return db, nil
		}}
}

// OpenPostgreSQL opens the database without making or changing its tables.
func OpenPostgreSQL(ctx context.Context, p PostgreSQL) (*sql.DB, error) {
	config, err := p.config()
	if err != nil {
		return nil, err
	}
	db := stdlib.OpenDB(*config, stdlib.OptionBeforeConnect(func(_ context.Context, c *pgx.ConnConfig) error {
		return p.credentials(c)
	}))
	db.SetMaxOpenConns(maxConnections)
	db.SetMaxIdleConns(maxIdleConnections)
	db.SetConnMaxIdleTime(idleTime)
	if err := db.PingContext(ctx); err != nil {
		return nil, errors.Join(err, db.Close())
	}
	return db, nil
}

// config is that of a connection, without what is read from the files. Nothing
// comes from the environment (PGHOST and the others) nor from a home directory.
func (p PostgreSQL) config() (*pgx.ConnConfig, error) {
	host, number, err := net.SplitHostPort(p.Address)
	if err != nil {
		return nil, fmt.Errorf("address: %w", err)
	}
	port, err := strconv.ParseUint(number, 10, 16)
	if err != nil {
		return nil, fmt.Errorf("address: %w", err)
	}
	c, err := pgx.ParseConfig("sslmode=disable passfile=/dev/null servicefile=/dev/null")
	if err != nil {
		return nil, err
	}
	c.Host, c.Port, c.Database, c.User, c.Password = host, uint16(port), p.Database, p.Username, ""
	c.Fallbacks, c.TLSConfig, c.ConnectTimeout = nil, nil, connectTimeout
	c.RuntimeParams = map[string]string{"application_name": "varco"}
	// Nothing is prepared on the server: it works through a pooler too, and
	// while another version of Varco changes the tables.
	c.DefaultQueryExecMode = pgx.QueryExecModeExec
	return c, nil
}

func (p PostgreSQL) credentials(c *pgx.ConnConfig) error {
	if p.PasswordFile != "" {
		data, err := os.ReadFile(p.PasswordFile)
		if err != nil {
			return fmt.Errorf("read the password: %w", err)
		}
		c.Password = strings.TrimRight(string(data), "\r\n")
	}
	if !p.TLS {
		return nil
	}
	c.TLSConfig = &tls.Config{ServerName: c.Host, MinVersion: tls.VersionTLS12}
	if p.CAFile != "" {
		data, err := os.ReadFile(p.CAFile)
		if err != nil {
			return fmt.Errorf("read the authority: %w", err)
		}
		c.TLSConfig.RootCAs = x509.NewCertPool()
		if !c.TLSConfig.RootCAs.AppendCertsFromPEM(data) {
			return fmt.Errorf("no certificate in %s", p.CAFile)
		}
	}
	return nil
}

// migratePostgreSQL brings the tables up to date, one replica at a time: the
// others wait. The lock is of a transaction, which a pooler keeps whole and which
// ends with a replica that dies.
func migratePostgreSQL(ctx context.Context, db *sql.DB) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, "SET LOCAL idle_in_transaction_session_timeout = '"+migrationHeld+"'"); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock($1)", int64(migrationLock)); err != nil {
		return err
	}
	return migrate(ctx, db, goose.DialectPostgres, "migrations/postgresql")
}
