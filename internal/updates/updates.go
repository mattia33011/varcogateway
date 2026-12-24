// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

// Package updates looks for a newer release of Varco, in the public registry its
// chart is published to. It asks for the list of versions and says nothing about
// the installation, not even its version.
package updates

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"sync/atomic"
	"time"

	"github.com/Masterminds/semver/v3"
)

const (
	registry   = "https://ghcr.io"
	repository = "mattia33011/charts/varco"
	releases   = "https://github.com/mattia33011/varcogateway/releases/tag/v"

	// every is how often the list is read; a failure is tried again sooner.
	every      = 24 * time.Hour
	afterError = time.Hour
	timeout    = 15 * time.Second
	maxAnswer  = 1 << 20
)

// Release is a version newer than the running one.
type Release struct {
	// Version is without the v.
	Version string
	// URL is the page of the release.
	URL string
}

// Checker remembers the newest release.
type Checker struct {
	logger   *slog.Logger
	registry string
	client   *http.Client
	current  *semver.Version
	newer    atomic.Pointer[Release]
}

// New returns a checker for the running version, or nil when that is not a
// release: a development build has nothing to compare.
func New(logger *slog.Logger, version string) *Checker {
	current, err := semver.StrictNewVersion(version)
	if err != nil {
		return nil
	}
	return &Checker{logger: logger, registry: registry, client: &http.Client{Timeout: timeout}, current: current}
}

// Known returns a checker that knows of a release and asks nobody.
func Known(release Release) *Checker {
	c := &Checker{}
	c.newer.Store(&release)
	return c
}

// Newer returns the newest release after the running version, nil when there is
// none or it is not known. A nil Checker knows of none.
func (c *Checker) Newer() *Release {
	if c == nil {
		return nil
	}
	return c.newer.Load()
}

// Run reads the list now and then, until ctx is done. A cluster without Internet
// is normal: a failure is only written in the log.
func (c *Checker) Run(ctx context.Context) {
	if c == nil {
		return
	}
	for {
		wait := every
		if err := c.check(ctx); err != nil && ctx.Err() == nil {
			c.logger.InfoContext(ctx, "could not look for a newer version of Varco", "error", err)
			wait = afterError
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}

func (c *Checker) check(ctx context.Context) error {
	// A public registry gives a token to anybody, and answers nobody without one.
	var token struct {
		Token string `json:"token"`
	}
	scope := url.Values{"service": {"ghcr.io"}, "scope": {"repository:" + repository + ":pull"}}
	if err := c.get(ctx, "/token?"+scope.Encode(), "", &token); err != nil {
		return err
	}
	var list struct {
		Tags []string `json:"tags"`
	}
	if err := c.get(ctx, "/v2/"+repository+"/tags/list?n=1000", token.Token, &list); err != nil {
		return err
	}
	newest := c.current
	for _, tag := range list.Tags {
		// What is not a version is another kind of tag; a prerelease is only for
		// who looks for it.
		if v, err := semver.StrictNewVersion(tag); err == nil && v.Prerelease() == "" && v.GreaterThan(newest) {
			newest = v
		}
	}
	if newest == c.current {
		c.newer.Store(nil)
		return nil
	}
	c.newer.Store(&Release{Version: newest.String(), URL: releases + newest.String()})
	return nil
}

func (c *Checker) get(ctx context.Context, path, token string, answer any) error {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, c.registry+path, http.NoBody)
	if err != nil {
		return fmt.Errorf("build the request: %w", err)
	}
	request.Header.Set("User-Agent", "varco")
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	response, err := c.client.Do(request)
	if err != nil {
		return fmt.Errorf("ask the registry: %w", err)
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("the registry answered %s", response.Status)
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, maxAnswer)).Decode(answer); err != nil {
		return fmt.Errorf("read the answer of the registry: %w", err)
	}
	return nil
}
