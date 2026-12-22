// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"regexp"
	"strings"
	"testing"
)

func TestIssuedKeys(t *testing.T) {
	seen := map[string]bool{}
	for range 200 {
		k := issueKey()
		text := k.value.reveal()
		sum := sha256.Sum256([]byte(text))
		if !regexp.MustCompile(`^vk_[A-Z2-7]{52}$`).MatchString(text) ||
			k.hash != "sha256:"+hex.EncodeToString(sum[:]) || k.prefix != text[:8] || seen[text] {
			t.Fatalf("key %+v", k)
		}
		seen[text] = true
		if name := newKeyName(); !regexp.MustCompile(`^key-[a-z2-7]{16}$`).MatchString(name) || strings.Contains(text, strings.ToUpper(name[4:])) {
			t.Fatalf("name %q", name)
		}
	}
}

// A value that is formatted, logged or encoded by mistake shows as a placeholder.
func TestKeyValuesDoNotLeakByAccident(t *testing.T) {
	v := issueKey().value
	text := v.reveal()
	var logs bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logs, nil))
	logger.Info("key", "value", v, "group", slog.GroupValue(slog.Any("v", v)))
	encoded, err := json.Marshal(map[string]any{"v": v})
	if err != nil {
		t.Fatal(err)
	}
	for _, shown := range []string{
		fmt.Sprint(v), fmt.Sprintf("%v %+v %#v %s %q", v, v, v, v, v), logs.String(), string(encoded),
		fmt.Errorf("failed: %w", fmt.Errorf("with %v", v)).Error(),
	} {
		if strings.Contains(shown, text[3:]) || !strings.Contains(shown, "redacted") {
			t.Errorf("shows %q", shown)
		}
	}
}
