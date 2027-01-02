// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"context"
)

// ListReleases returns the cached GitHub Release notes of Varco. When
// refresh=true is passed, the server re-checks the registry and GitHub Releases
// (subject to the cooldown in internal/updates). Only Operators are admitted by
// the permissions layer.
func (o operations) ListReleases(ctx context.Context, req ListReleasesRequestObject) (ListReleasesResponseObject, error) {
	if o.updates != nil && req.Params.Refresh != nil && *req.Params.Refresh {
		o.updates.CheckNow(ctx)
	}
	out := ListReleases200JSONResponse{
		CurrentVersion: o.version,
		Enabled:        o.updates != nil,
		Items:          []ReleaseNote{},
	}
	if o.updates == nil {
		return out, nil
	}
	if newer := o.updates.Newer(); newer != nil {
		out.LatestVersion = &newer.Version
	}
	snapshot := o.updates.Notes()
	out.Stale = snapshot.Failed
	if !snapshot.UpdatedAt.IsZero() {
		updatedAt := snapshot.UpdatedAt
		out.UpdatedAt = &updatedAt
	}
	out.Items = make([]ReleaseNote, 0, len(snapshot.Items))
	for _, n := range snapshot.Items {
		item := ReleaseNote{
			Version:    n.Version,
			Body:       n.Body,
			Url:        n.URL,
			Prerelease: n.Prerelease,
		}
		if n.Title != "" {
			title := n.Title
			item.Title = &title
		}
		if !n.PublishedAt.IsZero() {
			publishedAt := n.PublishedAt
			item.PublishedAt = &publishedAt
		}
		out.Items = append(out.Items, item)
	}
	return out, nil
}
