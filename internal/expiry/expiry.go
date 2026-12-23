// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

// Package expiry holds the one rule for what is about to expire, a certificate
// or a Key.
package expiry

import "time"

// Most is how long before the end a warning is given at the earliest.
const Most = 14 * 24 * time.Hour

// Soon tells whether what lives from start to end is about to expire: less than
// a sixth of its life is left, and never more than Most. By default cert-manager
// renews with a third left, so a certificate that is soon to expire was not
// renewed when it should have been. What has expired is no longer about to.
func Soon(start, end, now time.Time) bool {
	left := end.Sub(now)
	return left > 0 && left < min(end.Sub(start)/6, Most)
}
