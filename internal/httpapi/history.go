// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/http"
	"strconv"

	"github.com/mattia33011/varcogateway/internal/history"
)

// The size of a page of the history.
const (
	defaultHistoryLimit = 50
	maxHistoryLimit     = 200
)

// historyCursor is where the next page starts: the identifier of the last entry
// read, which only ever grows and is never reused, so that entries written or
// pruned meanwhile move nothing. Clients get it encoded and must not look into it.
func historyCursor(id int64) string {
	return base64.RawURLEncoding.EncodeToString([]byte("h" + strconv.FormatInt(id, 10)))
}

func parseHistoryCursor(cursor string) (int64, bool) {
	raw, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil || len(raw) < 2 || raw[0] != 'h' {
		return 0, false
	}
	id, err := strconv.ParseInt(string(raw[1:]), 10, 64)
	// Canonical only: one cursor for one page.
	if err != nil || id < 1 || historyCursor(id) != cursor {
		return 0, false
	}
	return id, true
}

func historyEntry(e history.Entry) HistoryEntry {
	out := HistoryEntry{
		Id: strconv.FormatInt(e.ID, 10), Time: e.Time, Actor: e.Actor,
		Action: HistoryEntryAction(e.Action), ResourceType: ResourceType(e.ResourceType),
		Outcome: HistoryEntryOutcome(e.Outcome), Confirmed: &e.Confirmed,
	}
	if e.ResourceName != "" {
		out.ResourceName = &e.ResourceName
	}
	if e.RelatedName != "" {
		out.RelatedName = &e.RelatedName
	}
	out.Method, out.Status = optional(e.Method), optional(e.Status)
	return out
}

// ListHistory reads the history, newest first. Who may enter the panel may read
// it. Entries hold names, actions and outcomes only.
func (o operations) ListHistory(ctx context.Context, req ListHistoryRequestObject) (ListHistoryResponseObject, error) {
	q := history.Query{Limit: defaultHistoryLimit}
	var errs []FieldError
	if p := req.Params.Limit; p != nil {
		if *p < 1 || *p > maxHistoryLimit {
			errs = append(errs, FieldError{Field: "limit", Message: "The limit is between 1 and 200."})
		} else {
			q.Limit = *p
		}
	}
	if c := req.Params.Cursor; c != nil {
		id, ok := parseHistoryCursor(*c)
		if !ok {
			errs = append(errs, FieldError{Field: "cursor", Message: "The cursor is not valid: use the one of the previous page."})
		}
		q.Before = id
	}
	if t := req.Params.ResourceType; t != nil {
		q.ResourceType = string(*t)
	}
	if n := req.Params.ResourceName; n != nil {
		if !history.RecordedName(*n) {
			errs = append(errs, FieldError{Field: "resourceName", Message: "This is not the name of a resource."})
		}
		q.ResourceName = *n
	}
	if len(errs) > 0 {
		return nil, refuse(http.StatusUnprocessableEntity, ProblemCodeValidationFailed, "The request is not valid.", errs...)
	}

	page, err := o.history.List(ctx, q)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errDatabaseUnavailable, err)
	}
	out := ListHistory200JSONResponse{Items: make([]HistoryEntry, 0, len(page.Entries))}
	for _, e := range page.Entries {
		out.Items = append(out.Items, historyEntry(e))
	}
	if page.More {
		next := historyCursor(page.Entries[len(page.Entries)-1].ID)
		out.NextCursor = &next
	}
	return out, nil
}
