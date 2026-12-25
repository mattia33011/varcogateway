// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

// Command varco runs the Varco panel.
//
//	varco [-config file]                         run the panel
//	varco -version                               print the version
//	varco [-config file] sessions revoke --all   end every session
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"regexp"
	"slices"
	"sync"
	"syscall"
	"time"

	"github.com/mattia33011/varcogateway/internal/auth"
	"github.com/mattia33011/varcogateway/internal/config"
	"github.com/mattia33011/varcogateway/internal/database"
	"github.com/mattia33011/varcogateway/internal/history"
	"github.com/mattia33011/varcogateway/internal/permissions"
	"github.com/mattia33011/varcogateway/internal/server"
	"github.com/mattia33011/varcogateway/internal/session"
	"github.com/mattia33011/varcogateway/internal/updates"
	"github.com/mattia33011/varcogateway/web"
)

const (
	defaultConfigPath = "/etc/varco/config.yaml"
	// databaseRetry is how often a database that cannot be opened is tried.
	databaseRetry = 10 * time.Second
	// historyPruning is how often old history is removed, historyPruningRetry
	// how soon after a failure.
	historyPruning      = time.Hour
	historyPruningRetry = time.Minute
)

// version is the version of Varco. The release build sets it with
// -ldflags "-X main.version=..." (make build-bin VERSION=...).
var version = "dev"

// stdout is where -version writes, replaced by the tests.
var stdout io.Writer = os.Stdout

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := run(ctx, os.Args[1:], os.Stderr)
	stop()
	os.Exit(code)
}

// run executes the command line and returns the exit code. Without a command it
// starts Varco and blocks until ctx is done.
func run(ctx context.Context, args []string, output io.Writer) int {
	flags := flag.NewFlagSet("varco", flag.ContinueOnError)
	flags.SetOutput(output)
	configPath := flags.String("config", defaultConfigPath, "path of the configuration file")
	showVersion := flags.Bool("version", false, "print the version and exit")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if *showVersion {
		_, _ = fmt.Fprintln(stdout, "varco", version)
		return 0
	}
	logger := newLogger(output)
	if flags.NArg() > 0 {
		if slices.Equal(flags.Args()[:min(2, flags.NArg())], []string{"sessions", "revoke"}) {
			return revokeSessions(ctx, logger, flags.Args()[2:], *configPath, output)
		}
		if flags.Arg(0) == "verifier" {
			return runVerifier(ctx, logger, flags.Args()[1:], output)
		}
		logger.ErrorContext(ctx, "unexpected arguments", "arguments", flags.Args())
		return 2
	}
	if err := serve(ctx, logger, *configPath); err != nil {
		logger.ErrorContext(ctx, "varco stopped", "error", err)
		return 1
	}
	return 0
}

// keyValue is a key value, or what may be one, inside a path.
var keyValue = regexp.MustCompile(`vk_[^/]*`)

// newLogger writes the log. A key value sent by mistake in place of an
// identifier is in the path of a request: it is hidden wherever a path is
// logged.
func newLogger(output io.Writer) *slog.Logger {
	return slog.New(slog.NewJSONHandler(output, &slog.HandlerOptions{
		ReplaceAttr: func(_ []string, a slog.Attr) slog.Attr {
			if a.Key == "path" && a.Value.Kind() == slog.KindString {
				a.Value = slog.StringValue(keyValue.ReplaceAllString(a.Value.String(), "vk_redacted"))
			}
			return a
		},
	}))
}

func serve(ctx context.Context, logger *slog.Logger, configPath string) error {
	cfg, err := config.Load(configPath)
	if err != nil {
		return err
	}
	logger.InfoContext(ctx, "configuration loaded",
		"file", configPath, "publicURL", cfg.PublicURL, "namespace", cfg.Namespace)
	if cfg.InsecurePublicURL() {
		logger.WarnContext(ctx, "the public address is plain http: the session cookie travels unprotected",
			"publicURL", cfg.PublicURL)
	}

	db := database.New(cfg.Database.Path, logger)
	sessions := session.NewStore(db.Conn)
	records := history.NewStore(db.Conn, logger)
	// The provider is not contacted here: if it cannot be reached only the login
	// fails.
	login, err := auth.New(auth.Options{
		Logger: logger, PublicURL: cfg.PublicURL, OIDC: cfg.OIDC, Sessions: sessions, History: records,
	})
	if err != nil {
		return err
	}

	cluster, err := clusterConfig()
	if err != nil {
		return err
	}
	panel, err := clusterPanel(cluster)
	if err != nil {
		return err
	}
	// The APIs of a Developer are listed with the ServiceAccount of Varco, and
	// then checked by name against the person.
	access, err := clusterPermissions(cluster, cfg.Namespace,
		permissions.WithApis(permissions.DeployedProtectedApis(panel, cfg.Namespace)),
		permissions.WithListCache(time.Duration(cfg.Permissions.ListCacheSeconds)*time.Second))
	if err != nil {
		return err
	}
	watched := newWatching(ctx, logger, cfg, cluster)
	prometheus, err := trafficReader(cfg.Prometheus)
	if err != nil {
		return err
	}

	recorder, err := newRecorder(logger, cfg, cluster, watched)
	if err != nil {
		return err
	}

	var newer *updates.Checker
	if cfg.Updates.Check {
		newer = updates.New(logger, version)
	}

	files, err := web.Dist()
	if err != nil {
		return fmt.Errorf("open embedded web panel: %w", err)
	}
	srv, err := server.New(server.Options{
		Logger:       logger,
		Web:          files,
		PublicURL:    cfg.PublicURL,
		Authenticate: login.Authenticate,
		Permissions:  access,
		History:      records,
		Login:        login,

		Cluster:           panel,
		Namespace:         cfg.Namespace,
		BackendNamespaces: cfg.BackendNamespaces,
		Gateways:          watched.checker,
		Controller:        watched,

		MaxPendingRequests: cfg.Requests.MaxPending,
		DefaultKeyLimit:    cfg.Keys.DefaultLimit,
		KeyMaxLifetimeDays: cfg.Keys.MaxLifetimeDays,
		Environments:       cfg.Environments,
		Version:            version,
		Updates:            newer,
		Sender:             watched.sender(),
		Traffic:            prometheus,
		Live:               watched.controller.Live,
		Recorder:           recorder,
	})
	if err != nil {
		return err
	}

	var listenConfig net.ListenConfig
	listener, err := listenConfig.Listen(ctx, "tcp", cfg.ListenAddress)
	if err != nil {
		return fmt.Errorf("listen: %w", err)
	}

	exposed, err := listenMetrics(ctx, logger, cfg, panel)
	if err != nil {
		return errors.Join(err, listener.Close())
	}

	copies, err := listenRecording(ctx, logger, cfg, recorder)
	if err != nil {
		return errors.Join(err, listener.Close(), exposed.close())
	}

	// A database that cannot be opened does not prevent startup.
	ctx, stopBackground := context.WithCancel(ctx)
	var background sync.WaitGroup
	background.Go(func() { db.KeepTrying(ctx, databaseRetry) })
	background.Go(func() {
		records.KeepPruning(ctx, cfg.History.RetentionDays, historyPruning, historyPruningRetry)
	})
	background.Go(func() { watched.run(ctx) })
	background.Go(func() { exposed.serve(ctx) })
	background.Go(func() { copies.serve(ctx) })
	background.Go(func() { recorder.Run(ctx) })
	background.Go(func() { newer.Run(ctx) })
	err = srv.Serve(ctx, listener)
	stopBackground()
	background.Wait()
	return errors.Join(err, db.Close())
}

// revokeSessions ends every session. It runs next to the server, on the same
// database.
func revokeSessions(ctx context.Context, logger *slog.Logger, args []string, configPath string, output io.Writer) int {
	flags := flag.NewFlagSet("varco sessions revoke", flag.ContinueOnError)
	flags.SetOutput(output)
	all := flags.Bool("all", false, "revoke every session")
	flags.StringVar(&configPath, "config", configPath, "path of the configuration file")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if !*all || flags.NArg() > 0 {
		logger.ErrorContext(ctx, "usage: varco sessions revoke --all")
		return 2
	}
	count, err := revokeAll(ctx, configPath)
	if err != nil {
		logger.ErrorContext(ctx, "sessions not revoked", "error", err)
		return 1
	}
	logger.InfoContext(ctx, "sessions revoked", "count", count)
	return 0
}

func revokeAll(ctx context.Context, configPath string) (count int64, err error) {
	cfg, err := config.Load(configPath)
	if err != nil {
		return 0, err
	}
	// A missing database means a wrong path: creating one would report success
	// without revoking anything.
	db, err := database.OpenExisting(ctx, cfg.Database.Path)
	if err != nil {
		return 0, err
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	return session.NewStore(session.Fixed(db)).RevokeAll(ctx)
}
