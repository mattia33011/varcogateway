// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package config

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"
)

const minimal = `
publicURL: https://varco.example.com
namespace: apim
oidc:
  issuerURL: https://id.example.com
  clientID: varco
`

const full = `
publicURL: https://varco.example.com
listenAddress: "127.0.0.1:9000"
namespace: apim
backendNamespaces: [shop, billing]
oidc:
  issuerURL: https://id.example.com/dex
  clientID: panel
  clientSecretFile: /tmp/secret
  usernameClaim: preferred_username
  groupsClaim: roles
  claimPrefix: "corp:"
  caBundle: ""
probe:
  caBundle: ""
database:
  path: /data/varco.db
history:
  retentionDays: 7
requests:
  retentionDays: 30
  maxPending: 3
keys:
  defaultLimit: 8
  maxLifetimeDays: 90
metrics:
  listenAddress: ":9090"
prometheus:
  url: http://prometheus.monitoring.svc:9090
  tokenFile: /tmp/token
recording:
  service: varco-recorder
  port: 4318
  panelPort: 9444
  certificateSecret: varco-recorder-tls
  authoritySecret: varco-ca
permissions:
  listCacheSeconds: 0
gatewayClasses:
  - name: agentgateway
    driver: agentgateway
    gateways:
      - namespace: agentgateway-system
        name: public
        probeAddress: public.agentgateway-system.svc
        probePort: 8080
        hosts:
          - name: api.example.com
            protocol: HTTPS
            certificateSecret: api-example-com
          - name: plain.example.com
            protocol: HTTP
  - name: other
    driver: core
    gateways:
      - namespace: edge
        name: internal
        hosts:
          - name: internal.example.com
            protocol: HTTP
`

// write stores content in a temporary config file.
func write(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// outside is a service account namespace file that does not exist, as when
// running outside a cluster.
func outside(t *testing.T) string {
	t.Helper()
	return filepath.Join(t.TempDir(), "namespace")
}

func testCA(t *testing.T) string {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "ca.example.com"},
		NotBefore:    time.Now(),
		NotAfter:     time.Now().Add(time.Hour),
		IsCA:         true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
}

// A class of Envoy Gateway needs the verifier, and an address for the probe.
func TestEnvoyGatewayNeedsTheVerifier(t *testing.T) {
	const class = minimal + `gatewayClasses:
  - name: envoy
    driver: envoy-gateway
    gateways:
      - namespace: edge
        name: public
        probeAddress: 10.0.0.10
`
	got, err := load(write(t, class+"verifier: {service: varco-verifier, port: 9443, certificateSecret: varco-verifier-tls, authoritySecret: varco-ca}\n"), outside(t))
	if err != nil || got.Verifier != (Verifier{Service: "varco-verifier", Port: 9443, CertificateSecret: "varco-verifier-tls", AuthoritySecret: "varco-ca"}) { //nolint:gosec // names of Secrets
		t.Fatalf("%+v, %v", got, err)
	}
	for name, test := range map[string]struct{ content, want string }{
		"no verifier":      {class, "verifier.service"},
		"no certificate":   {class + "verifier: {service: v, port: 9443}\n", "verifier.certificateSecret"},
		"one Secret":       {class + "verifier: {service: v, port: 9443, certificateSecret: a, authoritySecret: a}\n", "verifier.authoritySecret"},
		"no port":          {class + "verifier: {service: varco-verifier}\n", "verifier.port"},
		"not a name":       {class + "verifier: {service: \"a b\", port: 9090}\n", "verifier.service"},
		"no probe address": {strings.Replace(class, "        probeAddress: 10.0.0.10\n", "", 1) + "verifier: {service: v, port: 9090}\n", "probeAddress"},
	} {
		if _, err := load(write(t, test.content), outside(t)); err == nil || !strings.Contains(err.Error(), test.want) {
			t.Errorf("%s: %v, want %q", name, err, test.want)
		}
	}
}

func TestLoadDefaults(t *testing.T) {
	got, err := load(write(t, minimal), outside(t))
	if err != nil {
		t.Fatal(err)
	}
	want := &Config{
		PublicURL:         "https://varco.example.com",
		ListenAddress:     ":8080",
		Namespace:         "apim",
		BackendNamespaces: []string{"apim"},
		OIDC: OIDC{ //nolint:gosec // the path of a secret file, not a credential
			IssuerURL:        "https://id.example.com",
			ClientID:         "varco",
			ClientSecretFile: "/etc/varco/secrets/oidc-client-secret",
			UsernameClaim:    "email",
			GroupsClaim:      "groups",
			ClaimPrefix:      "oidc:",
		},
		Probe:       Probe{CertificateIntervalSeconds: 60},
		Database:    Database{Path: "/var/lib/varco/varco.db"},
		PostgreSQL:  PostgreSQL{Database: "varco", Username: "varco", TLS: true},
		History:     History{RetentionDays: 90},
		Requests:    Requests{RetentionDays: 90, MaxPending: 10},
		Keys:        Keys{DefaultLimit: 5},
		Permissions: Permissions{ListCacheSeconds: 30},
		Updates:     Updates{Check: true},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got  %+v\nwant %+v", got, want)
	}
}

func TestLoadFull(t *testing.T) {
	got, err := load(write(t, full), outside(t))
	if err != nil {
		t.Fatal(err)
	}
	if got.ListenAddress != "127.0.0.1:9000" || got.History.RetentionDays != 7 || got.Requests.RetentionDays != 30 || got.Requests.MaxPending != 3 || got.Keys.DefaultLimit != 8 || got.Permissions.ListCacheSeconds != 0 ||
		got.OIDC.ClaimPrefix != "corp:" || got.Database.Path != "/data/varco.db" {
		t.Errorf("explicit values not kept: %+v", got)
	}
	if got.Keys.MaxLifetimeDays != 90 || got.Metrics.ListenAddress != ":9090" ||
		got.Prometheus.URL != "http://prometheus.monitoring.svc:9090" || got.Prometheus.TokenFile != "/tmp/token" ||
		!got.Recording.Enabled() || got.Recording.Port != 4318 {
		t.Errorf("explicit values not kept: %+v", got)
	}
	if !reflect.DeepEqual(got.BackendNamespaces, []string{"shop", "billing"}) {
		t.Errorf("backendNamespaces = %v", got.BackendNamespaces)
	}
	if len(got.GatewayClasses) != 2 || len(got.GatewayClasses[0].Gateways[0].Hosts) != 2 {
		t.Fatalf("gatewayClasses = %+v", got.GatewayClasses)
	}
	if g := got.GatewayClasses[0].Gateways[0]; g.ProbeAddress != "public.agentgateway-system.svc" || g.ProbePort != 8080 {
		t.Errorf("probe address and port = %q %d", g.ProbeAddress, g.ProbePort)
	}
	if h := got.GatewayClasses[0].Gateways[0].Hosts[0]; h.CertificateSecret != "api-example-com" || h.Protocol != ProtocolHTTPS {
		t.Errorf("host = %+v", h)
	}
}

func TestLoadPostgreSQL(t *testing.T) {
	got, err := load(write(t, minimal+"postgresql: {address: \"db.example.com:5432\", passwordFile: /p}\nelection: {lease: varco}\n"), outside(t))
	if err != nil {
		t.Fatal(err)
	}
	want := PostgreSQL{Address: "db.example.com:5432", Database: "varco", Username: "varco", PasswordFile: "/p", TLS: true}
	if !got.PostgreSQL.Enabled() || got.PostgreSQL != want || got.Election.Lease != "varco" {
		t.Errorf("postgresql = %+v, election = %+v", got.PostgreSQL, got.Election)
	}
}

func TestLoadCABundle(t *testing.T) {
	indented := "    " + strings.ReplaceAll(strings.TrimSpace(testCA(t)), "\n", "\n    ")
	content := minimal + "probe:\n  caBundle: |\n" + indented + "\n"
	got, err := load(write(t, content), outside(t))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(got.Probe.CABundle, "-----BEGIN CERTIFICATE-----") {
		t.Errorf("caBundle = %q", got.Probe.CABundle)
	}
}

func TestLoadRejects(t *testing.T) {
	gateway := func(driver, extra, hosts string) string {
		return minimal + `
gatewayClasses:
  - name: gc
    driver: ` + driver + `
    gateways:
      - namespace: edge
        name: public
` + extra + `        hosts:
` + hosts
	}
	probe := "        probeAddress: public.edge.svc\n"
	httpHost := "          - {name: api.example.com, protocol: HTTP}\n"

	tests := map[string]struct {
		content string
		want    string
	}{
		"empty file":      {"", "publicURL"},
		"not yaml":        {"publicURL: [", "yaml"},
		"not a mapping":   {"- a\n- b\n", "cannot unmarshal"},
		"unknown field":   {minimal + "colour: blue\n", "colour"},
		"nested unknown":  {minimal + "history:\n  days: 3\n", "history.days"},
		"wrong case":      {minimal + "ListenAddress: \":1\"\n", "ListenAddress"},
		"duplicate key":   {minimal + "namespace: other\n", "namespace"},
		"second document": {minimal + "---\npublicURL: https://b.example.com\n", "single YAML document"},
		"wrong type":      {minimal + "history:\n  retentionDays: many\n", "retentionDays"},
		"certificate interval too short": {minimal + "probe:\n  certificateIntervalSeconds: 3\n",
			"probe.certificateIntervalSeconds"},
		"old field name":         {minimal + "oidc2: {}\n", "oidc2"},
		"missing publicURL":      {strings.Replace(minimal, "publicURL: https://varco.example.com", "", 1), "publicURL: required"},
		"missing issuer":         {strings.Replace(minimal, "  issuerURL: https://id.example.com\n", "", 1), "oidc.issuerURL: required"},
		"missing client id":      {strings.Replace(minimal, "  clientID: varco\n", "", 1), "oidc.clientID: required"},
		"missing namespace":      {strings.Replace(minimal, "namespace: apim\n", "", 1), "namespace: required"},
		"bad namespace":          {strings.Replace(minimal, "namespace: apim", "namespace: A_B", 1), "namespace"},
		"publicURL scheme":       {strings.Replace(minimal, "https://varco", "ftp://varco", 1), "publicURL"},
		"publicURL relative":     {strings.Replace(minimal, "https://varco.example.com", "varco.example.com", 1), "publicURL"},
		"publicURL path":         {strings.Replace(minimal, "varco.example.com", "varco.example.com/panel", 1), "publicURL"},
		"publicURL query":        {strings.Replace(minimal, "varco.example.com", "varco.example.com?a=1", 1), "publicURL"},
		"publicURL userinfo":     {strings.Replace(minimal, "varco.example.com", "u:p@varco.example.com", 1), "publicURL"},
		"issuer relative":        {strings.Replace(minimal, "https://id.example.com", "id.example.com", 1), "oidc.issuerURL"},
		"empty claim prefix":     {minimal + "  claimPrefix: \"\"\n", "oidc.claimPrefix"},
		"claim prefix system:":   {minimal + "  claimPrefix: \"system:\"\n", "oidc.claimPrefix"},
		"claim prefix in system": {minimal + "  claimPrefix: \"system:oidc:\"\n", "oidc.claimPrefix"},
		// A claim could complete it into a reserved name, such as system:masters.
		"claim prefix of system:":       {minimal + "  claimPrefix: sys\n", "oidc.claimPrefix"},
		"empty username":                {minimal + "  usernameClaim: \"\"\n", "oidc.usernameClaim"},
		"empty groups":                  {minimal + "  groupsClaim: \"\"\n", "oidc.groupsClaim"},
		"empty secret file":             {minimal + "  clientSecretFile: \"\"\n", "oidc.clientSecretFile"},
		"bad oidc CA":                   {minimal + "  caBundle: nonsense\n", "oidc.caBundle"},
		"bad probe CA":                  {minimal + "probe:\n  caBundle: nonsense\n", "probe.caBundle"},
		"empty listen":                  {minimal + "listenAddress: \"\"\n", "listenAddress"},
		"listen no port":                {minimal + "listenAddress: localhost\n", "listenAddress"},
		"listen bad port":               {minimal + "listenAddress: \":70000\"\n", "listenAddress"},
		"empty db path":                 {minimal + "database:\n  path: \"\"\n", "database.path"},
		"postgresql without a port":     {minimal + "postgresql: {address: db}\nelection: {lease: varco}\n", "postgresql.address"},
		"postgresql without a database": {minimal + "postgresql: {address: \"db:5432\", database: \"\"}\nelection: {lease: varco}\n", "postgresql.database"},
		"postgresql without a user":     {minimal + "postgresql: {address: \"db:5432\", username: \"\"}\nelection: {lease: varco}\n", "postgresql.username"},
		"postgresql CA without TLS":     {minimal + "postgresql: {address: \"db:5432\", tls: false, caFile: /ca}\nelection: {lease: varco}\n", "postgresql.caFile"},
		"postgresql without election":   {minimal + "postgresql: {address: \"db:5432\"}\n", "election.lease: required"},
		"election without postgresql":   {minimal + "election: {lease: varco}\n", "election.lease"},
		"recording with postgresql": {minimal + "postgresql: {address: \"db:5432\"}\nelection: {lease: varco}\n" +
			"recording:\n  listenAddress: \":4318\"\n  url: http://varco:4318\n", "recording: does not work"},
		"zero retention":                {minimal + "history:\n  retentionDays: 0\n", "history.retentionDays"},
		"short request retention":       {minimal + "requests:\n  retentionDays: 6\n", "requests.retentionDays"},
		"no pending requests":           {minimal + "requests:\n  maxPending: 0\n", "requests.maxPending"},
		"no default key limit":          {minimal + "keys:\n  defaultLimit: 0\n", "keys.defaultLimit"},
		"negative key life":             {minimal + "keys:\n  maxLifetimeDays: -1\n", "keys.maxLifetimeDays"},
		"metrics without a port":        {minimal + "metrics:\n  listenAddress: localhost\n", "metrics.listenAddress"},
		"metrics with the panel":        {minimal + "metrics:\n  listenAddress: \":8080\"\n", "metrics.listenAddress"},
		"recording with no port":        {minimal + "recording: {service: r, panelPort: 1, certificateSecret: a, authoritySecret: b}\n", "recording.port"},
		"recording on one port":         {minimal + "recording: {service: r, port: 1, panelPort: 1, certificateSecret: a, authoritySecret: b}\n", "recording.panelPort"},
		"recording with one Secret":     {minimal + "recording: {service: r, port: 1, panelPort: 2, certificateSecret: a, authoritySecret: a}\n", "recording.authoritySecret"},
		"recording with no certificate": {minimal + "recording: {service: r, port: 1, panelPort: 2, authoritySecret: a}\n", "recording.certificateSecret"},
		"recording at a wrong address":  {minimal + "recording: {service: r, port: 1, panelPort: 2, address: here, certificateSecret: a, authoritySecret: b}\n", "recording.address"},
		"recording nowhere":             {minimal + "recording: {port: 1, panelPort: 2, certificateSecret: a, authoritySecret: b}\n", "recording.service"},
		"prometheus address":            {minimal + "prometheus:\n  url: prometheus:9090\n", "prometheus.url"},
		"token without address":         {minimal + "prometheus:\n  tokenFile: /tmp/token\n", "prometheus.url"},
		"prometheus CA":                 {minimal + "prometheus:\n  url: https://p.example.com\n  caBundle: nothing\n", "prometheus.caBundle"},
		"negative list cache":           {minimal + "permissions:\n  listCacheSeconds: -1\n", "permissions.listCacheSeconds"},
		"long list cache":               {minimal + "permissions:\n  listCacheSeconds: 301\n", "permissions.listCacheSeconds"},
		"bad backend ns":                {minimal + "backendNamespaces: [\"a.b\"]\n", "backendNamespaces[0]"},
		"repeated backend ns":           {minimal + "backendNamespaces: [shop, shop]\n", "backendNamespaces[1]"},
		"gateway without environment":   {withEnvironments("[test]", ""), "gateways[0].environment: required"},
		"gateway of no environment":     {withEnvironments("[test]", "moon"), "gateways[0].environment"},
		"environment without a list":    {withEnvironments("[]", "test"), "gateways[0].environment"},
		"environment without a gateway": {withEnvironments("[test, production]", "test"), "environments[1]"},
		"repeated environment":          {withEnvironments("[test, test]", "test"), "environments[1]"},
		"bad environment":               {withEnvironments("[Test]", "Test"), "environments[0]"},
		"class without name":            {minimal + "gatewayClasses:\n  - driver: core\n", "gatewayClasses[0].name"},
		"class without driver":          {minimal + "gatewayClasses:\n  - name: gc\n", "gatewayClasses[0].driver"},
		"unknown driver":                {minimal + "gatewayClasses:\n  - {name: gc, driver: magic}\n", "gatewayClasses[0].driver"},
		"repeated class":                {minimal + "gatewayClasses:\n  - {name: gc, driver: core}\n  - {name: gc, driver: core}\n", "gatewayClasses[1].name"},
		"bad proxy namespace":           {strings.Replace(gateway("agentgateway", probe, httpHost), "    driver: agentgateway\n", "    driver: agentgateway\n    proxyNamespace: Not_One\n", 1), "proxyNamespace: \"Not_One\""},
		"missing probe address":         {gateway("agentgateway", "", httpHost), "probeAddress: required"},
		"probe with scheme":             {gateway("agentgateway", "        probeAddress: http://public.edge.svc\n", httpHost), "probeAddress"},
		"probe with port":               {gateway("agentgateway", "        probeAddress: public.edge.svc:80\n", httpHost), "probeAddress"},
		"probe port too high":           {gateway("agentgateway", probe+"        probePort: 70000\n", httpHost), "probePort"},
		"probe port negative":           {gateway("agentgateway", probe+"        probePort: -1\n", httpHost), "probePort"},
		"wildcard host":                 {gateway("agentgateway", probe, "          - {name: \"*.example.com\", protocol: HTTP}\n"), "hosts[0].name"},
		"ip host":                       {gateway("agentgateway", probe, "          - {name: 10.0.0.1, protocol: HTTP}\n"), "hosts[0].name"},
		"repeated host":                 {gateway("agentgateway", probe, httpHost+httpHost), "hosts[1].name"},
		"bad protocol":                  {gateway("agentgateway", probe, "          - {name: api.example.com, protocol: TCP}\n"), "hosts[0].protocol"},
		"https without cert":            {gateway("agentgateway", probe, "          - {name: api.example.com, protocol: HTTPS}\n"), "hosts[0].certificateSecret: required"},
		"http with cert":                {gateway("agentgateway", probe, "          - {name: api.example.com, protocol: HTTP, certificateSecret: x}\n"), "hosts[0].certificateSecret"},
		"repeated gateway": {minimal + `
gatewayClasses:
  - {name: a, driver: core, gateways: [{namespace: edge, name: public}]}
  - {name: b, driver: core, gateways: [{namespace: edge, name: public}]}
`, "gatewayClasses[1].gateways[0]"},
		"gateway without name": {minimal + "gatewayClasses:\n  - {name: a, driver: core, gateways: [{namespace: edge}]}\n", "gateways[0].name"},
		"gateway without ns":   {minimal + "gatewayClasses:\n  - {name: a, driver: core, gateways: [{name: public}]}\n", "gateways[0].namespace"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			_, err := load(write(t, tt.content), outside(t))
			if err == nil {
				t.Fatal("accepted")
			}
			if !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error %q does not mention %q", err, tt.want)
			}
		})
	}
}

func TestLoadReportsEveryProblem(t *testing.T) {
	_, err := load(write(t, "namespace: apim\n"), outside(t))
	if err == nil {
		t.Fatal("accepted")
	}
	for _, field := range []string{"publicURL", "oidc.issuerURL", "oidc.clientID"} {
		if !strings.Contains(err.Error(), field) {
			t.Errorf("error %q does not mention %s", err, field)
		}
	}
}

func TestLoadMissingFile(t *testing.T) {
	if _, err := Load(filepath.Join(t.TempDir(), "absent.yaml")); err == nil {
		t.Fatal("accepted")
	}
}

func TestNamespaceInCluster(t *testing.T) {
	saFile := write(t, "varco-system\n")
	withoutNamespace := strings.Replace(minimal, "namespace: apim\n", "", 1)

	got, err := load(write(t, withoutNamespace), saFile)
	if err != nil {
		t.Fatal(err)
	}
	if got.Namespace != "varco-system" {
		t.Errorf("namespace = %q", got.Namespace)
	}
	if !reflect.DeepEqual(got.BackendNamespaces, []string{"varco-system"}) {
		t.Errorf("backendNamespaces = %v", got.BackendNamespaces)
	}

	_, err = load(write(t, minimal), saFile)
	if err == nil || !strings.Contains(err.Error(), "outside the cluster") {
		t.Errorf("namespace set in cluster: err = %v", err)
	}
}

func TestNamespaceFileUnreadable(t *testing.T) {
	// A directory exists but cannot be read as a file.
	if _, err := load(write(t, minimal), t.TempDir()); err == nil {
		t.Fatal("accepted")
	}
}

func TestInsecurePublicURL(t *testing.T) {
	tests := map[string]bool{
		"https://varco.example.com": false,
		"http://varco.example.com":  true,
		"http://localhost:8080":     false,
		"http://127.0.0.1:8080":     false,
		"http://[::1]:8080":         false,
		"http://10.0.0.1":           true,
	}
	for raw, want := range tests {
		t.Run(strconv.Quote(raw), func(t *testing.T) {
			c := &Config{PublicURL: raw}
			if got := c.InsecurePublicURL(); got != want {
				t.Errorf("InsecurePublicURL() = %v, want %v", got, want)
			}
		})
	}
}

func TestPublicURLTrailingSlashRemoved(t *testing.T) {
	got, err := load(write(t, strings.Replace(minimal, "varco.example.com", "varco.example.com/", 1)), outside(t))
	if err != nil {
		t.Fatal(err)
	}
	if got.PublicURL != "https://varco.example.com" {
		t.Errorf("publicURL = %q", got.PublicURL)
	}
}

// withEnvironments is a configuration with one Gateway and a list of environments.
func withEnvironments(list, own string) string {
	out := minimal + "environments: " + list + "\ngatewayClasses:\n  - name: gc\n    driver: core\n    gateways:\n" +
		"      - namespace: edge\n        name: public\n"
	if own != "" {
		out += "        environment: " + own + "\n"
	}
	return out
}
