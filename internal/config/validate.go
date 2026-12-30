// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package config

import (
	"bytes"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"net"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

var dnsLabel = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

// knownDrivers are those compiled into the binary.
var knownDrivers = []string{DriverAgentgateway, DriverEnvoyGateway, DriverCore}

// isDNSName reports whether s is a lowercase DNS name, as Kubernetes requires
// for most resource names.
func isDNSName(s string) bool {
	if len(s) > 253 {
		return false
	}
	for label := range strings.SplitSeq(s, ".") {
		if !dnsLabel.MatchString(label) {
			return false
		}
	}
	return true
}

// problems collects everything wrong with a configuration, so that it can be
// fixed in one go.
type problems []error

func (p *problems) add(field, format string, args ...any) {
	*p = append(*p, fmt.Errorf("%s: "+format, append([]any{field}, args...)...))
}

// required reports an empty value and tells whether there is one to check.
func (p *problems) required(field, value string) bool {
	if value == "" {
		p.add(field, "required")
		return false
	}
	return true
}

func (p *problems) namespace(field, value string) {
	if p.required(field, value) && !dnsLabel.MatchString(value) {
		p.add(field, "%q is not a valid namespace name", value)
	}
}

func (p *problems) resourceName(field, value string) {
	if p.required(field, value) && !isDNSName(value) {
		p.add(field, "%q is not a valid resource name", value)
	}
}

func (p *problems) caBundle(field, value string) {
	if value == "" {
		return
	}
	if err := checkPEM([]byte(value)); err != nil {
		p.add(field, "%v", err)
	}
}

func checkPEM(data []byte) error {
	for n := 0; ; n++ {
		block, rest := pem.Decode(data)
		if block == nil {
			if n == 0 || len(bytes.TrimSpace(data)) > 0 {
				return errors.New("not a PEM bundle of certificates")
			}
			return nil
		}
		if block.Type != "CERTIFICATE" {
			return fmt.Errorf("unexpected PEM block %q", block.Type)
		}
		if _, err := x509.ParseCertificate(block.Bytes); err != nil {
			return fmt.Errorf("invalid certificate: %w", err)
		}
		data = rest
	}
}

// parseWebURL accepts absolute http and https addresses without credentials,
// query or fragment.
func parseWebURL(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	switch {
	case err != nil:
		return nil, errors.New("not a valid URL")
	case u.Scheme != "http" && u.Scheme != "https":
		return nil, errors.New("must start with http:// or https://")
	case u.Hostname() == "":
		return nil, errors.New("must contain a host")
	case u.User != nil:
		return nil, errors.New("must not contain credentials")
	case u.RawQuery != "" || u.ForceQuery || strings.Contains(raw, "#"):
		return nil, errors.New("must not contain a query or a fragment")
	}
	return u, nil
}

// InsecurePublicURL reports a plain http public address that is not local: the
// session cookie would travel unprotected.
func (c *Config) InsecurePublicURL() bool {
	u, err := url.Parse(c.PublicURL)
	if err != nil || u.Scheme != "http" {
		return false
	}
	host := u.Hostname()
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return false
	}
	ip := net.ParseIP(host)
	return ip == nil || !ip.IsLoopback()
}

func (c *Config) validate() error {
	var p problems

	if p.required("publicURL", c.PublicURL) {
		u, err := parseWebURL(c.PublicURL)
		switch {
		case err != nil:
			p.add("publicURL", "%v", err)
		case u.Path != "" && u.Path != "/":
			p.add("publicURL", "must not contain a path")
		}
	}
	if p.required("listenAddress", c.ListenAddress) {
		_, port, err := net.SplitHostPort(c.ListenAddress)
		if err == nil {
			_, err = strconv.ParseUint(port, 10, 16)
		}
		if err != nil {
			p.add("listenAddress", "%q is not in the form [host]:port", c.ListenAddress)
		}
	}
	if c.Namespace == "" {
		p.add("namespace", "required when running outside the cluster")
	} else {
		p.namespace("namespace", c.Namespace)
	}
	seenNamespaces := map[string]bool{}
	for i, ns := range c.BackendNamespaces {
		field := fmt.Sprintf("backendNamespaces[%d]", i)
		p.namespace(field, ns)
		if seenNamespaces[ns] {
			p.add(field, "%q is listed twice", ns)
		}
		seenNamespaces[ns] = true
	}

	c.validateOIDC(&p)
	p.caBundle("probe.caBundle", c.Probe.CABundle)
	if c.Probe.CertificateIntervalSeconds < MinCertificateIntervalSeconds {
		p.add("probe.certificateIntervalSeconds", "must be at least %d", MinCertificateIntervalSeconds)
	}
	p.required("database.path", c.Database.Path)
	c.validatePostgreSQL(&p)
	if c.History.RetentionDays < 1 {
		p.add("history.retentionDays", "must be at least 1")
	}
	if c.Requests.RetentionDays < MinRequestRetentionDays {
		p.add("requests.retentionDays", "must be at least %d", MinRequestRetentionDays)
	}
	if c.Requests.MaxPending < MinMaxPendingRequests {
		p.add("requests.maxPending", "must be at least %d", MinMaxPendingRequests)
	}
	if c.Keys.DefaultLimit < MinKeyLimit {
		p.add("keys.defaultLimit", "must be at least %d", MinKeyLimit)
	}
	if c.Permissions.ListCacheSeconds < 0 || c.Permissions.ListCacheSeconds > MaxListCacheSeconds {
		p.add("permissions.listCacheSeconds", "must be from 0 to %d", MaxListCacheSeconds)
	}
	if c.Keys.MaxLifetimeDays < 0 {
		p.add("keys.maxLifetimeDays", "must be at least 1, or 0 for no maximum")
	}
	c.validateMetrics(&p)
	c.validateRecording(&p)
	c.validateGatewayClasses(&p)

	return errors.Join(p...)
}

func (c *Config) validatePostgreSQL(p *problems) {
	if !c.PostgreSQL.Enabled() {
		if c.Election.Lease != "" {
			p.add("election.lease", "only used with postgresql.address: with SQLite Varco runs in one replica")
		}
		return
	}
	host, port, err := net.SplitHostPort(c.PostgreSQL.Address)
	if n, atoiErr := strconv.Atoi(port); err != nil || host == "" || atoiErr != nil || n < 1 || n > 65535 {
		p.add("postgresql.address", "%q is not in the form host:port", c.PostgreSQL.Address)
	}
	p.required("postgresql.database", c.PostgreSQL.Database)
	p.required("postgresql.username", c.PostgreSQL.Username)
	if c.PostgreSQL.CAFile != "" && !c.PostgreSQL.TLS {
		p.add("postgresql.caFile", "only used with postgresql.tls")
	}
	p.resourceName("election.lease", c.Election.Lease)
	if c.Recording.Enabled() {
		p.add("recording", "does not work with postgresql: each replica would take away what another records")
	}
}

func (c *Config) validateMetrics(p *problems) {
	if c.Metrics.ListenAddress != "" {
		_, port, err := net.SplitHostPort(c.Metrics.ListenAddress)
		if n, atoiErr := strconv.Atoi(port); err != nil || atoiErr != nil || n < 1 || n > 65535 {
			p.add("metrics.listenAddress", "%q is not a valid address: use host:port or :port", c.Metrics.ListenAddress)
		} else if _, panel, err := net.SplitHostPort(c.ListenAddress); err == nil && panel == port {
			p.add("metrics.listenAddress", "must not use the port of the panel")
		}
	}
	if c.Prometheus.URL == "" {
		if c.Prometheus.TokenFile != "" || c.Prometheus.CABundle != "" {
			p.add("prometheus.url", "required with the other settings of Prometheus")
		}
	} else if _, err := parseWebURL(c.Prometheus.URL); err != nil {
		p.add("prometheus.url", "%v", err)
	}
	p.caBundle("prometheus.caBundle", c.Prometheus.CABundle)
}

func (c *Config) validateRecording(p *problems) {
	r := c.Recording
	if r == (Recording{}) {
		return
	}
	p.resourceName("recording.service", r.Service)
	for field, port := range map[string]int{"recording.port": r.Port, "recording.panelPort": r.PanelPort} {
		if port < 1 || port > 65535 {
			p.add(field, "%d is not a port", port)
		}
	}
	if r.Port == r.PanelPort {
		p.add("recording.panelPort", "is the port of the Gateways")
	}
	if r.Address != "" {
		if _, _, err := net.SplitHostPort(r.Address); err != nil {
			p.add("recording.address", "%q is not a valid address: use host:port", r.Address)
		}
	}
	p.resourceName("recording.certificateSecret", r.CertificateSecret)
	p.resourceName("recording.authoritySecret", r.AuthoritySecret)
	if r.AuthoritySecret == r.CertificateSecret {
		p.add("recording.authoritySecret", "is the Secret of the certificate: the recorder must not read the authority")
	}
}

func (c *Config) validateOIDC(p *problems) {
	o := c.OIDC
	if p.required("oidc.issuerURL", o.IssuerURL) {
		if _, err := parseWebURL(o.IssuerURL); err != nil {
			p.add("oidc.issuerURL", "%v", err)
		}
	}
	p.required("oidc.clientID", o.ClientID)
	p.required("oidc.clientSecretFile", o.ClientSecretFile)
	p.required("oidc.usernameClaim", o.UsernameClaim)
	p.required("oidc.groupsClaim", o.GroupsClaim)
	if p.required("oidc.claimPrefix", o.ClaimPrefix) && reachesSystemNames(o.ClaimPrefix) {
		p.add("oidc.claimPrefix", "%q would let a claim become a name reserved by Kubernetes (%s)",
			o.ClaimPrefix, systemPrefix)
	}
	p.caBundle("oidc.caBundle", o.CABundle)
}

// systemPrefix starts the user and group names Kubernetes reserves, such as
// system:masters, which may do anything.
const systemPrefix = "system:"

// reachesSystemNames tells whether a name made of prefix and a claim could be a
// reserved one: the prefix is already reserved, or a claim could complete it.
func reachesSystemNames(prefix string) bool {
	return strings.HasPrefix(prefix, systemPrefix) || strings.HasPrefix(systemPrefix, prefix)
}

func (c *Config) validateGatewayClasses(p *problems) {
	classes := map[string]bool{}
	gateways := map[string]bool{}
	// Whether each environment has a Gateway.
	environments := map[string]bool{}
	for i, name := range c.Environments {
		field := fmt.Sprintf("environments[%d]", i)
		if p.required(field, name) && !dnsLabel.MatchString(name) {
			p.add(field, "%q must be lowercase letters, digits and dashes, at most 63 characters", name)
		}
		if _, twice := environments[name]; twice {
			p.add(field, "%q is listed twice", name)
		}
		environments[name] = false
	}
	usesVerifier := false
	for i, class := range c.GatewayClasses {
		field := fmt.Sprintf("gatewayClasses[%d]", i)
		p.resourceName(field+".name", class.Name)
		if classes[class.Name] {
			p.add(field+".name", "%q is listed twice", class.Name)
		}
		classes[class.Name] = true
		if p.required(field+".driver", class.Driver) && !slices.Contains(knownDrivers, class.Driver) {
			p.add(field+".driver", "%q is not one of %q", class.Driver, knownDrivers)
		}
		if class.ProxyNamespace != "" {
			p.namespace(field+".proxyNamespace", class.ProxyNamespace)
		}
		usesVerifier = usesVerifier || class.Driver == DriverEnvoyGateway
		for j, gw := range class.Gateways {
			gwField := fmt.Sprintf("%s.gateways[%d]", field, j)
			p.namespace(gwField+".namespace", gw.Namespace)
			p.resourceName(gwField+".name", gw.Name)
			key := gw.Namespace + "/" + gw.Name
			if gateways[key] {
				p.add(gwField, "Gateway %s is listed twice", key)
			}
			gateways[key] = true
			validateGateway(p, gwField, class.Driver, gw)
			_, known := environments[gw.Environment]
			switch {
			case len(environments) == 0 && gw.Environment != "":
				p.add(gwField+".environment", "only used with environments")
			case len(environments) > 0 && p.required(gwField+".environment", gw.Environment) && !known:
				p.add(gwField+".environment", "%q is not one of environments", gw.Environment)
			case known:
				environments[gw.Environment] = true
			}
		}
	}
	if usesVerifier || c.Verifier != (Verifier{}) {
		p.resourceName("verifier.service", c.Verifier.Service)
		if c.Verifier.Port < 1 || c.Verifier.Port > 65535 {
			p.add("verifier.port", "%d is not a port", c.Verifier.Port)
		}
		if c.Verifier.SharedLimit && (c.Verifier.HealthPort < 1 || c.Verifier.HealthPort > 65535) {
			p.add("verifier.healthPort", "%d is not a port", c.Verifier.HealthPort)
		}
		p.resourceName("verifier.certificateSecret", c.Verifier.CertificateSecret)
		if c.Verifier.AuthoritySecret != "" {
			p.resourceName("verifier.authoritySecret", c.Verifier.AuthoritySecret)
		}
		if c.Verifier.AuthoritySecret != "" && c.Verifier.AuthoritySecret == c.Verifier.CertificateSecret {
			p.add("verifier.authoritySecret", "is the Secret of the certificate: the verifier must not read the authority")
		}
	}
	for i, name := range c.Environments {
		if name != "" && !environments[name] {
			p.add(fmt.Sprintf("environments[%d]", i), "no Gateway belongs to %q", name)
		}
	}
}

func validateGateway(p *problems, field, driver string, gw Gateway) {
	// Only drivers that offer protected APIs need to probe the Gateway.
	switch {
	case gw.ProbeAddress == "":
		if driver == DriverAgentgateway || driver == DriverEnvoyGateway {
			p.add(field+".probeAddress", "required with driver %q", driver)
		}
	case !isDNSName(gw.ProbeAddress) && net.ParseIP(gw.ProbeAddress) == nil:
		p.add(field+".probeAddress", "%q must be a host name without scheme, port or path", gw.ProbeAddress)
	}

	if gw.ProbePort < 0 || gw.ProbePort > 65535 {
		p.add(field+".probePort", "%d is not a port", gw.ProbePort)
	}

	hosts := map[string]bool{}
	for k, host := range gw.Hosts {
		hostField := fmt.Sprintf("%s.hosts[%d]", field, k)
		if p.required(hostField+".name", host.Name) && (!isDNSName(host.Name) || net.ParseIP(host.Name) != nil) {
			p.add(hostField+".name", "%q is not an exact host name", host.Name)
		}
		if hosts[host.Name] {
			p.add(hostField+".name", "%q is listed twice", host.Name)
		}
		hosts[host.Name] = true
		switch host.Protocol {
		case ProtocolHTTPS:
			p.resourceName(hostField+".certificateSecret", host.CertificateSecret)
		case ProtocolHTTP:
			if host.CertificateSecret != "" {
				p.add(hostField+".certificateSecret", "only used with protocol %s", ProtocolHTTPS)
			}
		default:
			p.add(hostField+".protocol", "must be %s or %s", ProtocolHTTP, ProtocolHTTPS)
		}
	}
}
