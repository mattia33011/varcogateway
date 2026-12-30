// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

// Package keysmap is the ConfigMap that holds, as hashes, the Keys a route
// accepts. The drivers write it, and what checks a Key reads it: agentgateway by
// itself, the verifier of Varco for the implementations that cannot check a hash.
package keysmap

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
	"github.com/mattia33011/varcogateway/internal/driver"
)

const (
	// Label tells which route a ConfigMap holds the Keys of, by Selector. Its
	// value is never the same for two routes.
	Label = "varcogateway.dev/keys"

	suffix = "-keys"
	// placeEntry is the entry with the Place of the route. No Key has its name:
	// that of a resource has no underscore.
	placeEntry = "_route"
	hashPrefix = "sha256:"

	consumerField = "consumer"
	// NameField is the metadata with the name of the Key: what checks it is not told
	// that of the entry.
	NameField = "name"
	// ExpiryField is the metadata with the moment a Key expires, in RFC 3339. A
	// Key that never does has none.
	ExpiryField = "expiresAt"
)

// GVK is the kind of the ConfigMaps that hold the Keys.
var GVK = schema.GroupVersionKind{Version: "v1", Kind: "ConfigMap"}

// Name is the name of the ConfigMap with the Keys of a route.
func Name(route string) string { return route + suffix }

// RouteOf is the route a ConfigMap holds the Keys of, by its name.
func RouteOf(name string) (string, bool) { return strings.CutSuffix(name, suffix) }

// Selector is the value of Label for the Keys of a route. Label values are at
// most 63 characters, shorter than a route name can be.
func Selector(namespace, route string) string {
	digest := sha256.Sum256([]byte(namespace + "/" + route))
	return hex.EncodeToString(digest[:])[:40]
}

// entry is the value of an entry of the ConfigMap, as agentgateway reads it: the
// hash alone, never the value of the Key.
type entry struct {
	KeyHash  string            `json:"keyHash"`
	Metadata map[string]string `json:"metadata"`
}

// Place is where a route answers and what opens it, for what checks the Keys of
// several routes and has to tell which one a request is for.
type Place struct {
	// Gateway is a name for the Gateway, as the driver writes it.
	Gateway string `json:"gateway"`
	Host    string `json:"host"`
	// PathPrefix is matched as the Gateway API does (PathPrefix).
	PathPrefix string `json:"pathPrefix"`
	// Pass is the value of the gate of the route (driver.Gate).
	Pass string `json:"pass"`
	// Limit is counted for all the replicas together, nil when it is not.
	Limit *v1alpha1.RateLimit `json:"limit,omitempty"`
}

// PlaceOf reads the Place from a ConfigMap, false if it has none.
func PlaceOf(data map[string]string) (Place, bool) {
	var p Place
	err := json.Unmarshal([]byte(data[placeEntry]), &p)
	return p, err == nil && p.Gateway != "" && p.Host != "" && strings.HasPrefix(p.PathPrefix, "/") && p.Pass != ""
}

// Build returns the ConfigMap of a route, with an entry per Key, and one for the
// place unless it is nil: agentgateway reads every entry as a Key, and needs none. A hash given
// twice makes agentgateway behave in an undefined way, so only the first Key
// with it, in name order, is kept.
func Build(namespace, route string, keys []driver.Key, place *Place) *unstructured.Unstructured {
	sorted := slices.SortedFunc(slices.Values(keys), func(a, b driver.Key) int {
		return strings.Compare(a.Name, b.Name)
	})
	data := map[string]any{}
	seen := map[string]bool{}
	for _, key := range sorted {
		if seen[key.Hash] || !ValidHash(key.Hash) {
			continue
		}
		seen[key.Hash] = true
		// The name of an entry is free, and a Key has a unique name.
		metadata := map[string]string{consumerField: key.Consumer, NameField: key.Name}
		if key.ExpiresAt != nil {
			metadata[ExpiryField] = key.ExpiresAt.UTC().Format(time.RFC3339)
		}
		value, err := json.Marshal(entry{KeyHash: key.Hash, Metadata: metadata})
		if err != nil {
			continue // a struct of strings always marshals
		}
		data[key.Name] = string(value)
	}
	if place != nil {
		if value, err := json.Marshal(place); err == nil { //nolint:gosec // whoever reads the route reads the value too, and it opens nothing (driver.Gate)
			data[placeEntry] = string(value)
		}
	}
	return &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "v1", "kind": "ConfigMap",
		"metadata": map[string]any{
			"name": Name(route), "namespace": namespace,
			"labels": map[string]any{Label: Selector(namespace, route)},
		},
		"data": data,
	}}
}

// Expiry is when a Key stops being valid; the zero value is never.
type Expiry struct{ at time.Time }

// Passed tells whether the Key is no longer valid.
func (e Expiry) Passed(now time.Time) bool { return !e.at.IsZero() && !now.Before(e.at) }

// Held is what is known of a Key by its hash.
type Held struct {
	// Name is that of the Key resource.
	Name string
	Expiry
}

// Hashes reads the hashes of the entries of a ConfigMap, each with its Key. An
// entry that is not one of Varco is left out, and so is one with an expiry that
// cannot be read: it lets nobody in. Of two with the same hash, which Varco never
// writes, the first to expire counts.
func Hashes(data map[string]string) map[string]Held {
	hashes := make(map[string]Held, len(data))
	for name, value := range data {
		var e entry
		if json.Unmarshal([]byte(value), &e) != nil || !ValidHash(e.KeyHash) {
			continue
		}
		var end Expiry
		if text, has := e.Metadata[ExpiryField]; has {
			at, err := time.Parse(time.RFC3339, text)
			if err != nil || at.IsZero() {
				continue
			}
			end.at = at
		}
		if known, twice := hashes[e.KeyHash]; twice && !known.at.IsZero() && (end.at.IsZero() || known.at.Before(end.at)) {
			continue
		}
		hashes[e.KeyHash] = Held{Name: name, Expiry: end}
	}
	return hashes
}

// Hash is the hash of the value of a Key, in the form the entries hold.
func Hash(value string) string {
	digest := sha256.Sum256([]byte(value))
	return hashPrefix + hex.EncodeToString(digest[:])
}

// ValidHash tells whether a hash is in the form agentgateway accepts. It also
// keeps a plain value of a Key from ever being written: only a digest has this
// form.
func ValidHash(hash string) bool {
	digits, ok := strings.CutPrefix(hash, hashPrefix)
	if !ok || len(digits) != 64 {
		return false
	}
	_, err := hex.DecodeString(digits)
	return err == nil && digits == strings.ToLower(digits)
}
