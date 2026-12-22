// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package v1alpha1

import "testing"

func TestExternalHostRefusal(t *testing.T) {
	for _, host := range []string{
		"partner.example.com", "a", "echo.outside.svc.cluster.local", "10.1.2.3", "192.168.0.1", "172.16.5.4",
		"203.0.113.9", "1password.example.com", "x1.example", "host-1", "100.64.0.1",
	} {
		if got := ExternalHostRefusal(host); got != "" {
			t.Errorf("%q refused: %s", host, got)
		}
	}
	for _, host := range []string{
		"localhost", "api.localhost", "127.0.0.1", "127.1.2.3", "0.0.0.0", "0.1.2.3", "169.254.169.254",
		"2130706433", "127.1", "0x7f.0.0.1", "1.2.3", "010.0.0.1", "1.2.3.4.5", "example.123", "300.1.1.1",
	} {
		if got := ExternalHostRefusal(host); got == "" {
			t.Errorf("%q accepted", host)
		}
	}
}
