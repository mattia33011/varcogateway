// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"crypto/tls"
	"encoding/pem"
	"log/slog"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/alicebob/miniredis/v2"
)

// Whatever is wrong with the store, the verifier has a counter that lets requests
// pass, and that counts as soon as it is put right.
func TestAStoreThatIsWrongStopsNothing(t *testing.T) {
	server := httptest.NewTLSServer(nil) // for its certificate, valid for 127.0.0.1
	defer server.Close()
	store, err := miniredis.RunTLS(&tls.Config{Certificates: server.TLS.Certificates, MinVersion: tls.VersionTLS12})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	store.RequireAuth("right")
	dir := t.TempDir()
	o := storeOptions{address: store.Addr(), tls: true, caFile: filepath.Join(dir, "ca.crt"), passwordFile: filepath.Join(dir, "password")}
	write := func(path string, text []byte) {
		if err := os.WriteFile(path, text, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	c := o.counter(slog.New(slog.DiscardHandler))
	if c == nil {
		t.Fatal("no counter")
	}
	defer func() { _ = c.Close() }()
	certificate := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw})
	for _, step := range []struct {
		name         string
		ca, password string
		want         bool
	}{
		{name: "no file"},
		{name: "no certificate in it", ca: "nothing", password: "right"},
		{name: "a wrong password", ca: string(certificate), password: "wrong"},
		{name: "put right", ca: string(certificate), password: "right\n", want: true},
	} {
		if step.ca != "" {
			write(o.caFile, []byte(step.ca))
			write(o.passwordFile, []byte(step.password))
		}
		if got := c.Answers(t.Context()); got != step.want {
			t.Errorf("%s: answers = %v", step.name, got)
		}
	}
	if (storeOptions{}).counter(slog.New(slog.DiscardHandler)) != nil {
		t.Error("a counter without a store")
	}
}
