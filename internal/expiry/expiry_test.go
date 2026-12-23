// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package expiry_test

import (
	"testing"
	"time"

	"github.com/mattia33011/varcogateway/internal/expiry"
)

func TestSoon(t *testing.T) {
	const day = 24 * time.Hour
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for name, c := range map[string]struct {
		life, left time.Duration
		want       bool
	}{
		"a year, 15 days left":  {365 * day, 15 * day, false},
		"a year, 13 days left":  {365 * day, 13 * day, true},
		"90 days, 14 days left": {90 * day, 14 * day, false},
		"90 days, 13 days left": {90 * day, 13 * day, true},
		"45 days, 8 days left":  {45 * day, 8 * day, false},
		"45 days, 7 days left":  {45 * day, 7 * day, true},
		"6 days, 25 hours left": {6 * day, 25 * time.Hour, false},
		"6 days, 23 hours left": {6 * day, 23 * time.Hour, true},
		"expired":               {90 * day, -time.Hour, false},
		"at the very end":       {90 * day, 0, false},
	} {
		t.Run(name, func(t *testing.T) {
			end := start.Add(c.life)
			if got := expiry.Soon(start, end, end.Add(-c.left)); got != c.want {
				t.Errorf("Soon = %v, want %v", got, c.want)
			}
		})
	}
}
