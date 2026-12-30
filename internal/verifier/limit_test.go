// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package verifier

import (
	"log/slog"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/alicebob/miniredis/v2"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
	"github.com/mattia33011/varcogateway/internal/counter"
	"github.com/mattia33011/varcogateway/internal/driver/agentgateway"
	"github.com/mattia33011/varcogateway/internal/driver/envoygateway"
	"github.com/mattia33011/varcogateway/internal/driver/keysmap"
	"github.com/mattia33011/varcogateway/internal/driver/sharedlimit"
)

func counting(t *testing.T, v *Verifier, address string) {
	t.Helper()
	c := counter.New(slog.New(slog.DiscardHandler), counter.Options{Address: address})
	t.Cleanup(func() { _ = c.Close() })
	v.Count(c)
}

func TestTheVerifiersCountTogether(t *testing.T) {
	limit := v1alpha1.RateLimit{Requests: 3, Unit: v1alpha1.RateLimitPerMinute}
	path := sharedlimit.Path("varco-shop", limit)
	limited := placed("varco-orders", &keysmap.Place{Gateway: "gw", Host: "api.example.test", PathPrefix: "/orders", Pass: "orders", Limit: &limit}, key)
	replicas := func(t *testing.T, address string) []*Verifier {
		t.Helper()
		a, _ := started(t, limited)
		b, _ := started(t, limited)
		counting(t, a, address)
		counting(t, b, address)
		return []*Verifier{a, b}
	}
	codes := func(n int, send func(i int) *httptest.ResponseRecorder) (list []int, last *httptest.ResponseRecorder) {
		for i := range n {
			last = send(i)
			list = append(list, last.Code)
		}
		return list, last
	}
	refusal := func(t *testing.T, w *httptest.ResponseRecorder) {
		t.Helper()
		after, err := strconv.Atoi(w.Header().Get("Retry-After"))
		if strings.TrimSpace(w.Body.String()) != sharedlimit.Body || err != nil || after < 1 || after > 60 || w.Header().Get(envoygateway.PassHeader) != "" {
			t.Errorf("refusal = %q %v", w.Body, w.Header())
		}
	}
	same := func(t *testing.T, got []int, want ...int) {
		t.Helper()
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("answers = %v, want %v", got, want)
			}
		}
	}

	t.Run("a Protected API, by its address", func(t *testing.T) {
		v := replicas(t, miniredis.RunT(t).Addr())
		// Only a valid Key counts.
		wrong, _ := codes(10, func(i int) *httptest.ResponseRecorder {
			return askAt(v[i%2], "gw", "api.example.test", "/orders", "vk_wrong")
		})
		same(t, wrong, 401, 401, 401, 401, 401)
		got, last := codes(5, func(i int) *httptest.ResponseRecorder { return askAt(v[i%2], "gw", "api.example.test", "/orders", key) })
		same(t, got, 200, 200, 200, 429, 429)
		refusal(t, last)
	})
	t.Run("the limit is in the path", func(t *testing.T) {
		v := replicas(t, miniredis.RunT(t).Addr())
		got, last := codes(5, func(i int) *httptest.ResponseRecorder { return ask(v[i%2], "GET", path+"/shop/1") })
		same(t, got, 200, 200, 200, 429, 429)
		refusal(t, last)
	})
	t.Run("without the store everything passes", func(t *testing.T) {
		store := miniredis.RunT(t)
		v := replicas(t, store.Addr())
		store.Close()
		got, _ := codes(5, func(int) *httptest.ResponseRecorder { return askAt(v[0], "gw", "api.example.test", "/orders", key) })
		same(t, got, 200, 200, 200, 200, 200)
		got, _ = codes(5, func(int) *httptest.ResponseRecorder { return ask(v[1], "GET", path) })
		same(t, got, 200, 200, 200, 200, 200)
	})
	t.Run("before it has read the Keys, or with no store at all", func(t *testing.T) {
		got, _ := codes(5, func(int) *httptest.ResponseRecorder { return ask(New(), "GET", path) })
		same(t, got, 200, 200, 200, 200, 200)
	})
	t.Run("the use of a Key is known with a limit too", func(t *testing.T) {
		v := replicas(t, miniredis.RunT(t).Addr())[0]
		n := &notebook{}
		v.Record(uses(t, n))
		r := httptest.NewRequestWithContext(t.Context(), "GET", sharedlimit.Path("varco-orders", limit), nil)
		r.Header.Set(agentgateway.KeyHeader, "a")
		v.ServeHTTP(httptest.NewRecorder(), r)
		v.uses.flush(t.Context())
		if days, _ := n.read(); days["a"] == "" {
			t.Error("not known")
		}
	})
}

func TestTellsWhetherItCounts(t *testing.T) {
	code := func(v *Verifier) int { // on the port that is not encrypted
		w := httptest.NewRecorder()
		v.plainly(w, httptest.NewRequestWithContext(t.Context(), "GET", CountingPath, nil))
		return w.Code
	}
	v := New()
	if got := code(v); got != 404 {
		t.Errorf("without a store: %d", got)
	}
	store := miniredis.RunT(t)
	counting(t, v, store.Addr())
	if got := code(v); got != 200 {
		t.Errorf("with a store: %d", got)
	}
	store.Close()
	if got := code(v); got != 503 {
		t.Errorf("with a store that is down: %d", got)
	}
}
