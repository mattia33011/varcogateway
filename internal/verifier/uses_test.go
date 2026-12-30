// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package verifier

import (
	"context"
	"errors"
	"log/slog"
	"maps"
	"net/http/httptest"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/mattia33011/varcogateway/internal/driver/agentgateway"
	"github.com/mattia33011/varcogateway/internal/driver/envoygateway"
	"github.com/mattia33011/varcogateway/internal/driver/keysmap"
)

// notebook is a cluster that holds the days, and what it answers.
type notebook struct {
	mu     sync.Mutex
	days   map[string]string
	writes int
	fails  func(key string) error
}

func (n *notebook) write(_ context.Context, key, day string) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.writes++
	if n.fails != nil {
		if err := n.fails(key); err != nil {
			return err
		}
	}
	n.days[key] = day
	return nil
}

func (n *notebook) read() (map[string]string, int) {
	n.mu.Lock()
	defer n.mu.Unlock()
	return maps.Clone(n.days), n.writes
}

func uses(t *testing.T, n *notebook) *Uses {
	t.Helper()
	n.days = map[string]string{}
	return newUses(slog.New(slog.DiscardHandler), n.write)
}

func TestTheDayIsWrittenOnceADay(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		n := &notebook{}
		u := uses(t, n)
		go u.Run(t.Context())
		first := time.Now().UTC().Format(time.DateOnly)
		for range 1000 {
			u.Saw("a")
		}
		u.Saw("")
		synctest.Wait()
		if days, writes := n.read(); writes != 1 || days["a"] != first {
			t.Fatalf("%d writes, %v", writes, days)
		}
		time.Sleep(24 * time.Hour)
		u.Saw("a")
		u.Saw("b")
		synctest.Wait()
		next := time.Now().UTC().Format(time.DateOnly)
		if days, writes := n.read(); writes != 3 || days["a"] != next || days["b"] != next || next == first {
			t.Fatalf("%d writes, %v", writes, days)
		}
		// A clock that goes back.
		u.now = func() time.Time { return time.Now().Add(-48 * time.Hour) }
		u.Saw("a")
		synctest.Wait()
		if days, writes := n.read(); writes != 3 || days["a"] != next {
			t.Errorf("a day was taken back: %d writes, %v", writes, days)
		}
	})
}

// What cannot be written waits, and holds back neither the others nor a request.
func TestADayThatCannotBeWritten(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		gone := apierrors.NewNotFound(schema.GroupResource{Resource: "keys"}, "gone")
		down := true
		n := &notebook{fails: func(key string) error {
			switch {
			case key == "gone":
				return gone
			case key == "bad" && down:
				return errors.New("refused")
			}
			return nil
		}}
		u := uses(t, n)
		go u.Run(t.Context())
		for _, key := range []string{"gone", "bad", "good"} {
			u.Saw(key)
		}
		synctest.Wait()
		if days, _ := n.read(); days["good"] == "" || days["bad"] != "" {
			t.Fatalf("days = %v", days)
		}
		n.mu.Lock()
		down = false
		n.mu.Unlock()
		time.Sleep(writeAgain + time.Second)
		synctest.Wait()
		days, writes := n.read()
		if days["bad"] == "" {
			t.Errorf("not written later: %v", days)
		}
		time.Sleep(time.Hour)
		synctest.Wait()
		if _, now := n.read(); now != writes {
			t.Errorf("%d more writes with nothing to write", now-writes)
		}
	})
}

func TestWhatIsLeftIsWrittenAtTheEnd(t *testing.T) {
	n := &notebook{}
	u := uses(t, n)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	u.Saw("a")
	u.Run(ctx)
	if days, _ := n.read(); days["a"] == "" {
		t.Error("a day was lost")
	}
}

// Only a request that is let in is a use, whoever checks the Key.
func TestWhatCountsAsAUse(t *testing.T) {
	m := placed("varco-orders", &keysmap.Place{Gateway: "gw", Host: "api.example.test", PathPrefix: "/orders", Pass: pass}, key, "vk_second", "vk_third")
	m.Data["c"] = `{"keyHash":"` + keysmap.Hash("vk_third") + `","metadata":{"expiresAt":"2020-01-01T00:00:00Z"}}`
	for name, test := range map[string]struct {
		path, authorization, told, want string
	}{
		"a valid Key, by address":    {path: envoygateway.AskPath("gw") + "/orders/1", authorization: "Bearer " + key, want: "a"},
		"a valid Key, by name":       {path: envoygateway.CheckPath("varco-orders", pass), authorization: "Bearer vk_second", want: "b"},
		"a wrong Key":                {path: envoygateway.CheckPath("varco-orders", pass), authorization: "Bearer vk_wrong"},
		"an expired one":             {path: envoygateway.CheckPath("varco-orders", pass), authorization: "Bearer vk_third"},
		"told by a Gateway":          {path: agentgateway.UsePath("varco-orders"), told: "b", want: "b"},
		"told, expired":              {path: agentgateway.UsePath("varco-orders"), told: "c"},
		"told, not of the route":     {path: agentgateway.UsePath("varco-orders"), told: "z"},
		"told, of a route not known": {path: agentgateway.UsePath("varco-new"), told: "a"},
		"told, without a name":       {path: agentgateway.UsePath("varco-orders")},
	} {
		t.Run(name, func(t *testing.T) {
			v, _ := started(t, m)
			n := &notebook{}
			v.Record(uses(t, n))
			r := httptest.NewRequestWithContext(t.Context(), "GET", test.path, nil)
			r.Host = "api.example.test"
			if test.authorization != "" {
				r.Header.Set("Authorization", test.authorization)
			}
			if test.told != "" {
				r.Header.Set(agentgateway.KeyHeader, test.told)
			}
			w := httptest.NewRecorder()
			v.ServeHTTP(w, r)
			// Who only tells never gets a no: the Gateway would refuse the request.
			if _, tells := agentgateway.ParseUsePath(test.path); tells && w.Code != 200 {
				t.Errorf("status %d", w.Code)
			}
			v.uses.flush(t.Context())
			days, _ := n.read()
			if len(days) > 1 || (test.want != "") != (len(days) == 1) || test.want != "" && days[test.want] == "" {
				t.Errorf("days = %v, want %q", days, test.want)
			}
		})
	}
}

// Before it has read anything it still says yes to who only tells.
func TestTellingAUseIsNeverRefused(t *testing.T) {
	v := New()
	w := httptest.NewRecorder()
	v.ServeHTTP(w, httptest.NewRequestWithContext(t.Context(), "GET", agentgateway.UsePath("varco-orders"), nil))
	if w.Code != 200 {
		t.Errorf("status %d", w.Code)
	}
}
