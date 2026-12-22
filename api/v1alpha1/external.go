// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package v1alpha1

import (
	"net/netip"
	"strings"
)

// ExternalHostRefusal returns why a host name that passes the format of
// Hostname may not be the backend of an API, or "" if it may.
//
// An external backend lets whoever can write an Api make the proxy open
// connections, so a few destinations are refused that are never a service
// somebody means to expose and that reach the machine of the proxy itself or the
// metadata of the cloud it runs in: localhost, the loopback range, the whole
// "this network" range 0.0.0.0/8 and the link-local range 169.254.0.0/16.
// Everything else is accepted, private ranges and names of the cluster
// included: they are where most backends are. A name that is only digits at the
// end is taken for an address and must be a full IPv4 one, as the number forms
// of an address ("2130706433", "127.1") would otherwise slip through the DNS
// of the proxy. Egress is for the operator to limit with a NetworkPolicy; this is
// not a substitute.
func ExternalHostRefusal(host string) string {
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return "localhost is the proxy itself, not an external host."
	}
	last := host[strings.LastIndexByte(host, '.')+1:]
	if last == "" || last[0] < '0' || last[0] > '9' {
		return ""
	}
	// No letters in the last label: a name can not end like this.
	addr, err := netip.ParseAddr(host)
	if err != nil || !addr.Is4() {
		return "A host that ends with a number must be a whole IPv4 address, such as 192.0.2.10."
	}
	if addr.IsLoopback() || addr.IsUnspecified() || addr.As4()[0] == 0 || addr.IsLinkLocalUnicast() {
		return "Loopback, \"this network\" and link-local addresses are not allowed."
	}
	return ""
}
