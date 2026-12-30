// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

// Package sharedlimit is what the drivers and the verifier agree on to count the
// requests to an API for all the replicas of a Gateway together. A Gateway asks the
// verifier at every request, and refuses those that it refuses. The limit that each
// replica keeps by itself stays beside it, for when nobody can count.
package sharedlimit

import (
	"strconv"
	"strings"
	"time"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
	"github.com/mattia33011/varcogateway/internal/driver"
)

const path = "/limit/"

// Path is where a Gateway asks about a request to a route. It says the limit, so
// that the verifier has nothing to look for. A Gateway may add the path of the
// request to it.
func Path(route string, l v1alpha1.RateLimit) string {
	return path + route + "/" + strconv.FormatInt(int64(l.Requests), 10) + "/" + string(l.Unit)
}

// Parse is the reverse of Path.
func Parse(asked string) (route string, l v1alpha1.RateLimit, ok bool) {
	rest, ok := strings.CutPrefix(asked, path)
	if !ok {
		return "", l, false
	}
	parts := strings.SplitN(rest, "/", 4)
	if len(parts) < 3 || parts[0] == "" {
		return "", l, false
	}
	requests, err := strconv.ParseInt(parts[1], 10, 32)
	if err != nil {
		return "", l, false
	}
	l.Requests, l.Unit = int32(requests), v1alpha1.RateLimitUnit(parts[2])
	return parts[0], l, Per(l) > 0
}

// Per is the time a limit is for, zero for a limit that is none.
func Per(l v1alpha1.RateLimit) time.Duration {
	switch {
	case l.Requests < 1:
	case l.Unit == v1alpha1.RateLimitPerSecond:
		return time.Second
	case l.Unit == v1alpha1.RateLimitPerMinute:
		return time.Minute
	}
	return 0
}

// Body is what the verifier answers, with 429, to a request over the limit.
const Body = driver.SharedThrottleBody
