// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

// Package updates looks for a newer release of Varco, in the public registry its
// chart is published to, and caches published release notes from GitHub. It asks
// for the list of versions and releases and says nothing about the installation,
// not even its version.
package updates

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Masterminds/semver/v3"
)

const (
	registry    = "https://ghcr.io"
	repository  = "mattia33011/charts/varco"
	releases    = "https://github.com/mattia33011/varcogateway/releases/tag/v"
	releasesAPI = "https://api.github.com/repos/mattia33011/varcogateway/releases?per_page=30"

	// every is how often the registry is read; notesEvery is how often GitHub
	// Releases are read (conditional requests with ETag keep 304 free of rate
	// limit cost). A failure is tried again sooner.
	every          = 24 * time.Hour
	notesEvery     = 6 * time.Hour
	afterError     = time.Hour
	manualCooldown = time.Minute
	timeout        = 15 * time.Second
	maxAnswer      = 1 << 20
	maxNotesAnswer = 2 << 20
)

// Release is a version newer than the running one.
type Release struct {
	// Version is without the v.
	Version string
	// URL is the page of the release.
	URL string
}

// Note is a published GitHub Release with its patch notes.
type Note struct {
	// Version is the tag without a leading v.
	Version string
	// Title is the name of the release, or empty when absent.
	Title string
	// Body is the Markdown text of the release notes.
	Body string
	// URL is the page of the release on GitHub.
	URL string
	// PublishedAt is when the release was published.
	PublishedAt time.Time
	// Prerelease is true for prerelease versions.
	Prerelease bool
}

// NotesSnapshot is the cached state of GitHub Release notes.
type NotesSnapshot struct {
	// Items are published releases, newest first (drafts excluded).
	Items []Note
	// UpdatedAt is when GitHub Releases were last read successfully. Zero until
	// the first successful read.
	UpdatedAt time.Time
	// Failed is true when the last read attempt failed.
	Failed bool
}

// Checker remembers the newest release and cached release notes.
type Checker struct {
	logger      *slog.Logger
	registry    string
	releasesURL string
	client      *http.Client
	current     *semver.Version
	now         func() time.Time
	newer       atomic.Pointer[Release]
	notes       atomic.Pointer[NotesSnapshot]
	etagMu      sync.Mutex
	etag        string
	checkMu     sync.Mutex
	lastCheck   time.Time
}

// New returns a checker for the running version, or nil when that is not a
// release: a development build has nothing to compare.
func New(logger *slog.Logger, version string) *Checker {
	current, err := semver.StrictNewVersion(version)
	if err != nil {
		return nil
	}
	return &Checker{
		logger:      logger,
		registry:    registry,
		releasesURL: releasesAPI,
		client:      &http.Client{Timeout: timeout},
		current:     current,
		now:         time.Now,
	}
}

// Known returns a checker that knows of a release and asks nobody.
func Known(release Release) *Checker {
	c := &Checker{}
	c.newer.Store(&release)
	return c
}

// KnownNotes returns a checker with cached notes that asks nobody.
func KnownNotes(snapshot NotesSnapshot) *Checker {
	c := &Checker{}
	copied := NotesSnapshot{
		Items:     slices.Clone(snapshot.Items),
		UpdatedAt: snapshot.UpdatedAt,
		Failed:    snapshot.Failed,
	}
	c.notes.Store(&copied)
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

// Notes returns the cached GitHub Release notes. A nil Checker returns an empty
// snapshot.
func (c *Checker) Notes() NotesSnapshot {
	if c == nil {
		return NotesSnapshot{}
	}
	if s := c.notes.Load(); s != nil {
		return NotesSnapshot{
			Items:     slices.Clone(s.Items),
			UpdatedAt: s.UpdatedAt,
			Failed:    s.Failed,
		}
	}
	return NotesSnapshot{}
}

// CheckNow immediately re-checks both the registry and GitHub Releases unless
// a check already ran within manualCooldown. A nil Checker or one without
// endpoints does nothing.
func (c *Checker) CheckNow(ctx context.Context) {
	if c == nil || (c.registry == "" && c.releasesURL == "") {
		return
	}
	c.checkMu.Lock()
	defer c.checkMu.Unlock()
	now := c.now
	if now == nil {
		now = time.Now
	}
	if !c.lastCheck.IsZero() && now().Sub(c.lastCheck) < manualCooldown {
		return
	}
	c.lastCheck = now()
	if c.registry != "" {
		if err := c.check(ctx); err != nil && ctx.Err() == nil {
			c.logger.InfoContext(ctx, "could not look for a newer version of Varco", "error", err)
		}
	}
	if c.releasesURL != "" {
		if err := c.checkNotes(ctx); err != nil && ctx.Err() == nil {
			c.logger.InfoContext(ctx, "could not read release notes of Varco", "error", err)
		}
	}
}

// Run reads the registry and GitHub Releases now and then, until ctx is done. A
// cluster without Internet is normal: a failure is only written in the log.
func (c *Checker) Run(ctx context.Context) {
	if c == nil {
		return
	}
	nextRegistry := c.now()
	nextNotes := nextRegistry
	for {
		now := c.now()
		if !now.Before(nextRegistry) {
			wait := every
			c.checkMu.Lock()
			c.lastCheck = c.now()
			err := c.check(ctx)
			c.checkMu.Unlock()
			if err != nil && ctx.Err() == nil {
				c.logger.InfoContext(ctx, "could not look for a newer version of Varco", "error", err)
				wait = afterError
			}
			nextRegistry = c.now().Add(wait)
		}
		if !now.Before(nextNotes) {
			wait := notesEvery
			c.checkMu.Lock()
			c.lastCheck = c.now()
			err := c.checkNotes(ctx)
			c.checkMu.Unlock()
			if err != nil && ctx.Err() == nil {
				c.logger.InfoContext(ctx, "could not read release notes of Varco", "error", err)
				wait = afterError
			}
			nextNotes = c.now().Add(wait)
		}
		next := nextRegistry
		if nextNotes.Before(next) {
			next = nextNotes
		}
		wait := max(next.Sub(c.now()), 0)
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}

func (c *Checker) checkNotes(ctx context.Context) error {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, c.releasesURL, http.NoBody)
	if err != nil {
		return fmt.Errorf("build the request: %w", err)
	}
	request.Header.Set("User-Agent", "varco")
	request.Header.Set("Accept", "application/vnd.github+json")
	c.etagMu.Lock()
	etag := c.etag
	c.etagMu.Unlock()
	if etag != "" {
		request.Header.Set("If-None-Match", etag)
	}
	response, err := c.client.Do(request)
	if err != nil {
		c.markNotesFailed()
		return fmt.Errorf("ask GitHub Releases: %w", err)
	}
	defer func() { _ = response.Body.Close() }()

	if response.StatusCode == http.StatusNotModified {
		var prev []Note
		if s := c.notes.Load(); s != nil {
			prev = s.Items
		}
		c.notes.Store(&NotesSnapshot{Items: prev, UpdatedAt: c.now(), Failed: false})
		return nil
	}
	if response.StatusCode != http.StatusOK {
		c.markNotesFailed()
		return fmt.Errorf("GitHub Releases answered %s", response.Status)
	}

	var raw []struct {
		TagName     string    `json:"tag_name"`
		Name        string    `json:"name"`
		Body        string    `json:"body"`
		HTMLURL     string    `json:"html_url"`
		PublishedAt time.Time `json:"published_at"`
		Draft       bool      `json:"draft"`
		Prerelease  bool      `json:"prerelease"`
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, maxNotesAnswer)).Decode(&raw); err != nil {
		c.markNotesFailed()
		return fmt.Errorf("read the answer of GitHub Releases: %w", err)
	}
	items := make([]Note, 0, len(raw))
	for _, r := range raw {
		if r.Draft || r.TagName == "" {
			continue
		}
		version := strings.TrimPrefix(r.TagName, "v")
		pageURL := r.HTMLURL
		if pageURL == "" {
			pageURL = releases + version
		}
		items = append(items, Note{
			Version:     version,
			Title:       strings.TrimSpace(r.Name),
			Body:        r.Body,
			URL:         pageURL,
			PublishedAt: r.PublishedAt,
			Prerelease:  r.Prerelease,
		})
	}
	if newETag := response.Header.Get("ETag"); newETag != "" {
		c.etagMu.Lock()
		c.etag = newETag
		c.etagMu.Unlock()
	}
	c.notes.Store(&NotesSnapshot{Items: items, UpdatedAt: c.now(), Failed: false})
	return nil
}

func (c *Checker) markNotesFailed() {
	var prev NotesSnapshot
	if s := c.notes.Load(); s != nil {
		prev = *s
	}
	prev.Failed = true
	c.notes.Store(&prev)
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
