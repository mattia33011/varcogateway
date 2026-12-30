// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

// Package config reads the configuration file of Varco. The file is read once at
// startup; anything unknown or invalid in it prevents startup.
package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strings"

	yamlv3 "go.yaml.in/yaml/v3"
	"sigs.k8s.io/json"
	"sigs.k8s.io/yaml"
)

// serviceAccountNamespaceFile is present in every pod with a service account
// token and holds the namespace of the pod.
const serviceAccountNamespaceFile = "/var/run/secrets/kubernetes.io/serviceaccount/namespace"

// Drivers compiled into the binary.
const (
	DriverAgentgateway = "agentgateway"
	DriverCore         = "core"
	DriverEnvoyGateway = "envoy-gateway"
)

// Protocols a host can be exposed with.
const (
	ProtocolHTTP  = "HTTP"
	ProtocolHTTPS = "HTTPS"
)

// Config is the content of the configuration file.
type Config struct {
	// PublicURL is the only address of the panel, without a trailing slash.
	PublicURL     string `json:"publicURL"`
	ListenAddress string `json:"listenAddress"`
	// Namespace holds the Varco resources and the generated ones. In a cluster
	// it is the namespace of the pod and must not be set in the file.
	Namespace string `json:"namespace"`
	// BackendNamespaces defaults to Namespace alone.
	BackendNamespaces []string    `json:"backendNamespaces"`
	OIDC              OIDC        `json:"oidc"`
	Probe             Probe       `json:"probe"`
	Database          Database    `json:"database"`
	PostgreSQL        PostgreSQL  `json:"postgresql"`
	Election          Election    `json:"election"`
	History           History     `json:"history"`
	Requests          Requests    `json:"requests"`
	Keys              Keys        `json:"keys"`
	Permissions       Permissions `json:"permissions"`
	Metrics           Metrics     `json:"metrics"`
	Prometheus        Prometheus  `json:"prometheus"`
	Recording         Recording   `json:"recording"`
	Verifier          Verifier    `json:"verifier"`
	// Environments are the names of the environments, in the order an API is
	// promoted through them. Without any, the Gateways belong to none.
	Environments   []string       `json:"environments"`
	Updates        Updates        `json:"updates"`
	GatewayClasses []GatewayClass `json:"gatewayClasses"`
}

// OIDC configures the login of the operator.
type OIDC struct {
	IssuerURL        string `json:"issuerURL"`
	ClientID         string `json:"clientID"`
	ClientSecretFile string `json:"clientSecretFile"`
	UsernameClaim    string `json:"usernameClaim"`
	GroupsClaim      string `json:"groupsClaim"`
	// ClaimPrefix is prepended to the user and group names.
	ClaimPrefix string `json:"claimPrefix"`
	// CABundle is an optional PEM bundle.
	CABundle string `json:"caBundle"`
}

// Probe configures the requests that verify exposed APIs.
type Probe struct {
	// CABundle is an optional PEM bundle trusted besides the system authorities,
	// for the certificates of HTTPS hosts and the one the request without a key
	// meets.
	CABundle string `json:"caBundle"`
	// CertificateIntervalSeconds is how often the certificate of an HTTPS host
	// is looked at again while it has deployed APIs: once for the host, whatever
	// its number of APIs.
	CertificateIntervalSeconds int `json:"certificateIntervalSeconds"`
}

// Bounds of Probe.CertificateIntervalSeconds: the default, and the least that is
// accepted, so that a host is not asked for its certificate every second.
const (
	DefaultCertificateIntervalSeconds = 60
	MinCertificateIntervalSeconds     = 10
)

// Database locates the database of sessions and history, which is not used with
// PostgreSQL.
type Database struct {
	Path string `json:"path"`
}

// PostgreSQL is where several replicas of Varco share sessions, history and what
// they tell each other. The Operator gives it, and a database of its own in it,
// which Username owns. Off when Address is empty: SQLite, and one replica.
type PostgreSQL struct {
	// Address is host:port.
	Address  string `json:"address"`
	Database string `json:"database"`
	Username string `json:"username"`
	// PasswordFile is read at every connection. Empty when no password is asked.
	PasswordFile string `json:"passwordFile"`
	// TLS is on by default: the certificate must be valid for the host of Address.
	TLS bool `json:"tls"`
	// CAFile has the authorities to trust in place of those of the system.
	CAFile string `json:"caFile"`
}

// Enabled tells whether several replicas can run.
func (p PostgreSQL) Enabled() bool { return p.Address != "" }

// Election chooses the one replica that runs the controllers.
type Election struct {
	// Lease is the name of the Lease in the namespace of Varco: all the replicas of
	// an installation have the same, and no other has it. Needed with PostgreSQL.
	Lease string `json:"lease"`
}

// History configures the retention of history entries.
type History struct {
	RetentionDays int `json:"retentionDays"`
}

// Requests configures the access requests of Developers.
type Requests struct {
	// RetentionDays is how long a decided request (approved, rejected or
	// withdrawn) is kept, from the decision. Pending requests never expire.
	RetentionDays int `json:"retentionDays"`
	// MaxPending is how many requests a person may have pending at once.
	MaxPending int `json:"maxPending"`
}

// Keys configures the Keys of the Consumers that have an owner.
type Keys struct {
	// DefaultLimit is how many Keys, not counting those revoked or being
	// revoked, a Consumer with an owner may hold when it sets no limit itself.
	DefaultLimit int `json:"defaultLimit"`
	// MaxLifetimeDays is the longest life of a Key made in the panel, which then
	// needs an expiry. Zero means no maximum. Keys that exist already, and those
	// made with kubectl, are not touched.
	MaxLifetimeDays int `json:"maxLifetimeDays"`
}

// Metrics configures what Varco exposes to Prometheus.
type Metrics struct {
	// ListenAddress is where /metrics is served, without authentication. Empty
	// means nowhere. It cannot be the address of the panel.
	ListenAddress string `json:"listenAddress"`
}

// Recording lets a person see the calls of an API for a few minutes. It says where the
// recorder is, which the chart installs when recording is turned on; off when Service
// is empty.
type Recording struct {
	// Service is the name of its Service, in the namespace of Varco.
	Service string `json:"service"`
	// Port is where the Gateways send the copies of the calls, and PanelPort where the
	// panel asks for them. Both are encrypted.
	Port      int `json:"port"`
	PanelPort int `json:"panelPort"`
	// Address is another host and port where the panel finds PanelPort, for a Varco that
	// runs outside the cluster.
	Address string `json:"address"`
	// ClusterDomain is the DNS domain of the cluster, for the Gateways that need a whole
	// name. Without it the name ends in .svc.
	ClusterDomain string `json:"clusterDomain"`
	// CertificateSecret is the Secret, there too, that the recorder takes its
	// certificate from, and AuthoritySecret the one with the authority of Varco that
	// makes it.
	CertificateSecret string `json:"certificateSecret"`
	AuthoritySecret   string `json:"authoritySecret"`
}

// Enabled tells whether calls can be recorded.
func (r Recording) Enabled() bool { return r.Service != "" }

// Verifier says where the Gateways of the driver envoy-gateway ask whether a Key
// is valid. The chart installs it, and writes this, when a class uses that driver,
// or when it is asked for: to know the last use of a Key, or to share a rate limit.
type Verifier struct {
	// Service is the name of its Service, in the namespace of Varco.
	Service string `json:"service"`
	// Port is the one that is encrypted.
	Port int `json:"port"`
	// CertificateSecret is the Secret, there too, that the verifier takes its
	// certificate from.
	CertificateSecret string `json:"certificateSecret"`
	// AuthoritySecret is the Secret with the authority of Varco, which then makes
	// and renews that certificate. Empty, the certificate is the Operator's.
	AuthoritySecret string `json:"authoritySecret"`
	// SharedLimit tells that the verifier has a store, and counts the rate limits in
	// it for all the replicas of a Gateway together.
	SharedLimit bool `json:"sharedLimit"`
	// HealthPort is the one that is not encrypted, where the verifier says whether
	// the store answers. Needed with SharedLimit.
	HealthPort int `json:"healthPort"`
}

// Prometheus locates the Prometheus that scrapes the Gateways, for the traffic of
// the APIs. It is optional: nothing else needs it.
type Prometheus struct {
	URL string `json:"url"`
	// TokenFile holds a bearer token, read at every query.
	TokenFile string `json:"tokenFile"`
	// CABundle is an optional PEM bundle.
	CABundle string `json:"caBundle"`
}

// Bounds of Keys.DefaultLimit: the default, and the least that is accepted.
const (
	DefaultKeyLimit = 5
	MinKeyLimit     = 1
)

// Updates configures the look for a newer version of Varco.
type Updates struct {
	// Check asks the public registry of Varco for its versions, once a day, and
	// the panel tells Operators about a newer one.
	Check bool `json:"check"`
}

// Permissions configures how the panel checks what people may do.
type Permissions struct {
	// ListCacheSeconds is how long the list of the APIs that a Developer sees is
	// kept for that person. Zero turns the cache off. Opening one API and every
	// action are always checked live.
	ListCacheSeconds int `json:"listCacheSeconds"`
}

// Bounds of Permissions.ListCacheSeconds: the default, and the most that is
// accepted, so that a permission taken away is not seen for long.
const (
	DefaultListCacheSeconds = 30
	MaxListCacheSeconds     = 300
)

// Bounds of Requests.RetentionDays: the default, and the least that is
// accepted, so that a receipt lives long enough to be seen.
const (
	DefaultRequestRetentionDays = 90
	MinRequestRetentionDays     = 7
)

// Bounds of Requests.MaxPending: the default, and the least that is accepted.
const (
	DefaultMaxPendingRequests = 10
	MinMaxPendingRequests     = 1
)

// GatewayClass binds a GatewayClass to a driver and lists its allowed Gateways.
type GatewayClass struct {
	Name   string `json:"name"`
	Driver string `json:"driver"`
	// ProxyNamespace is where the proxies of these Gateways run, when it is not the
	// namespace of each Gateway. Optional: only to count them.
	ProxyNamespace string    `json:"proxyNamespace"`
	Gateways       []Gateway `json:"gateways"`
}

// Gateway is a Gateway that APIs may be exposed on.
type Gateway struct {
	Namespace string `json:"namespace"`
	Name      string `json:"name"`
	// Environment is one of Environments, required when there are any.
	Environment string `json:"environment"`
	// ProbeAddress is a host name without scheme or port.
	ProbeAddress string `json:"probeAddress"`
	// ProbePort is the port of ProbeAddress that the Gateway answers on, when it
	// is not the standard one of the protocol (80 for HTTP, 443 for HTTPS): a
	// forwarded port, for one. Zero means the standard one.
	ProbePort int `json:"probePort"`
	// Hosts are given to Varco: each must be served by nothing else on this
	// Gateway, because the ListenerSet of Varco takes the whole host. See
	// docs/host-dedicati.md.
	Hosts []Host `json:"hosts"`
}

// Host is an exact host name allowed on a Gateway.
type Host struct {
	Name     string `json:"name"`
	Protocol string `json:"protocol"`
	// CertificateSecret names a Secret in the Varco namespace, for HTTPS.
	CertificateSecret string `json:"certificateSecret"`
}

func defaults() Config {
	return Config{
		ListenAddress: ":8080",
		OIDC: OIDC{ //nolint:gosec // the path of a secret file, not a credential
			ClientSecretFile: "/etc/varco/secrets/oidc-client-secret",
			UsernameClaim:    "email",
			GroupsClaim:      "groups",
			ClaimPrefix:      "oidc:",
		},
		Probe:       Probe{CertificateIntervalSeconds: DefaultCertificateIntervalSeconds},
		Database:    Database{Path: "/var/lib/varco/varco.db"},
		PostgreSQL:  PostgreSQL{Database: "varco", Username: "varco", TLS: true},
		History:     History{RetentionDays: 90},
		Requests:    Requests{RetentionDays: DefaultRequestRetentionDays, MaxPending: DefaultMaxPendingRequests},
		Keys:        Keys{DefaultLimit: DefaultKeyLimit},
		Permissions: Permissions{ListCacheSeconds: DefaultListCacheSeconds},
		Updates:     Updates{Check: true},
	}
}

// Load reads, completes and validates the configuration file at path.
func Load(path string) (*Config, error) {
	return load(path, serviceAccountNamespaceFile)
}

func load(path, namespaceFile string) (*Config, error) {
	data, err := os.ReadFile(path) //nolint:gosec // the path is chosen by whoever starts the process
	if err != nil {
		return nil, fmt.Errorf("read config file: %w", err)
	}
	c := defaults()
	if err := decodeStrict(data, &c); err != nil {
		return nil, fmt.Errorf("config file %s: %w", path, err)
	}
	if err := c.resolveNamespace(namespaceFile); err != nil {
		return nil, fmt.Errorf("config file %s: %w", path, err)
	}
	if err := c.validate(); err != nil {
		return nil, fmt.Errorf("config file %s is invalid:\n%w", path, err)
	}
	c.PublicURL = strings.TrimSuffix(c.PublicURL, "/")
	if len(c.BackendNamespaces) == 0 {
		c.BackendNamespaces = []string{c.Namespace}
	}
	return &c, nil
}

// InClusterNamespace is the namespace of the pod.
func InClusterNamespace() (string, error) {
	data, err := os.ReadFile(serviceAccountNamespaceFile)
	if err != nil {
		return "", fmt.Errorf("find the namespace of the pod: %w", err)
	}
	return strings.TrimSpace(string(data)), nil
}

// decodeStrict decodes a single YAML document, rejecting duplicate keys and
// fields that do not match a known name exactly, case included.
func decodeStrict(data []byte, c *Config) error {
	if err := singleDocument(data); err != nil {
		return err
	}
	asJSON, err := yaml.YAMLToJSONStrict(data)
	if err != nil {
		return err
	}
	strictErrs, err := json.UnmarshalStrict(asJSON, c)
	if err != nil {
		return err
	}
	return errors.Join(strictErrs...)
}

// singleDocument rejects files with more than one YAML document, because all but
// the first would be silently ignored.
func singleDocument(data []byte) error {
	dec := yamlv3.NewDecoder(bytes.NewReader(data))
	for n := 0; ; n++ {
		var node yamlv3.Node
		err := dec.Decode(&node)
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		if n > 0 {
			return errors.New("the file must contain a single YAML document")
		}
	}
}

func (c *Config) resolveNamespace(namespaceFile string) error {
	data, err := os.ReadFile(namespaceFile) //nolint:gosec // fixed path outside of tests
	switch {
	case errors.Is(err, fs.ErrNotExist):
		// Outside the cluster only the file can tell; validate requires it.
		return nil
	case err != nil:
		return fmt.Errorf("namespace: read service account namespace: %w", err)
	case c.Namespace != "":
		return errors.New("namespace: only allowed outside the cluster; in a cluster Varco uses the namespace of its pod")
	}
	c.Namespace = strings.TrimSpace(string(data))
	return nil
}
