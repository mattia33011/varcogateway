// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"log/slog"
	"strings"
)

// Key values. A value exists in memory from its generation to the answer that
// creates the key, and nowhere else: the cluster holds its hash and its first
// characters, nothing else holds anything. keyValue makes a slip hard to make:
// whatever formats it, logs it or encodes it gets a placeholder, and only reveal
// gives the text back.

const (
	// keyPrefix starts every key value, so that it can be recognised.
	keyPrefix = "vk_"
	// shownPrefix is how much of a value is kept to recognise it: the prefix and
	// five characters, 25 of the 256 bits of the random part.
	shownPrefix = len(keyPrefix) + 5
	redacted    = keyPrefix + "[redacted]"
)

// keyValue is the text of a key value.
type keyValue struct{ text string }

func (keyValue) String() string               { return redacted }
func (keyValue) GoString() string             { return redacted }
func (keyValue) LogValue() slog.Value         { return slog.StringValue(redacted) }
func (keyValue) MarshalText() ([]byte, error) { return []byte(redacted), nil }

// reveal returns the text, for the answer that shows it once.
func (v keyValue) reveal() string { return v.text }

// issuedKey is a new key: its value, and what the cluster may know of it.
type issuedKey struct {
	value  keyValue
	hash   string
	prefix string
}

// issueKey generates a key from the random source of the system: 256 bits, in
// two draws of 128, as capital letters and digits.
func issueKey() issuedKey {
	text := keyPrefix + rand.Text() + rand.Text()
	sum := sha256.Sum256([]byte(text))
	return issuedKey{
		value:  keyValue{text},
		hash:   "sha256:" + hex.EncodeToString(sum[:]),
		prefix: text[:shownPrefix],
	}
}

// newKeyName generates the name of the resource of a key. It is drawn on its
// own: it tells nothing of the value.
func newKeyName() string {
	return "key-" + strings.ToLower(rand.Text()[:16])
}
