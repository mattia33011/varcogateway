// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"

	"github.com/mattia33011/varcogateway/internal/database"
)

// copyHistory copies the history of an installation that moves from SQLite to
// PostgreSQL, with Varco stopped. It takes what it needs from the command line, as
// the chart runs it before there is a configuration with PostgreSQL.
func copyHistory(ctx context.Context, logger *slog.Logger, args []string, output io.Writer) int {
	flags := flag.NewFlagSet("varco history copy", flag.ContinueOnError)
	flags.SetOutput(output)
	from := flags.String("from", "", "path of the SQLite database, which is left as it is")
	var to database.PostgreSQL
	flags.StringVar(&to.Address, "address", "", "host:port of PostgreSQL")
	flags.StringVar(&to.Database, "database", "varco", "the database in it")
	flags.StringVar(&to.Username, "username", "varco", "the owner of that database")
	flags.StringVar(&to.PasswordFile, "password-file", "", "the file with the password")
	flags.BoolVar(&to.TLS, "tls", true, "connect with TLS")
	flags.StringVar(&to.CAFile, "ca-file", "", "the file with the authorities to trust, in place of those of the system")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if *from == "" || to.Address == "" || flags.NArg() > 0 {
		logger.ErrorContext(ctx, "usage: varco history copy -from <file> -address <host:port> ...")
		return 2
	}
	db := database.NewPostgreSQL(to, logger)
	copied, err := database.CopyHistory(ctx, *from, db)
	if errors.Is(err, database.ErrNotEmpty) {
		err = fmt.Errorf("%w: if it was copied already, turn postgresql.copyHistory off", err)
	}
	if err = errors.Join(err, db.Close()); err != nil {
		logger.ErrorContext(ctx, "history not copied: nothing was written", "error", err)
		return 1
	}
	logger.InfoContext(ctx, "history copied", "entries", copied, "from", *from, "to", to.Address)
	return 0
}
