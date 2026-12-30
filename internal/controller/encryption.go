// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package controller

import (
	"bytes"
	"cmp"
	"context"
	"fmt"
	"slices"
	"sync"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/util/workqueue"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	ctrloptions "sigs.k8s.io/controller-runtime/pkg/controller"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
	"sigs.k8s.io/controller-runtime/pkg/source"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
	"github.com/mattia33011/varcogateway/internal/authority"
	"github.com/mattia33011/varcogateway/internal/driver"
	"github.com/mattia33011/varcogateway/internal/driver/keysmap"
	"github.com/mattia33011/varcogateway/internal/endpoints"
	"github.com/mattia33011/varcogateway/internal/expiry"
)

// A Gateway sends the Keys of its callers to a service of Varco, to ask whether
// they are valid, and copies of the calls to another, while they are recorded: never
// in clear (docs/adr/0008 and 0005). What that takes is of the core
// of Kubernetes and of the Gateway API, whatever the Gateway is:
//
//   - a Secret with the authority of Varco, and one with the certificate of the
//     service, which the chart makes empty and only Varco fills. An Operator who
//     gives a certificate of their own takes the place of both;
//   - a ConfigMap with the authorities to trust;
//   - a BackendTLSPolicy, without which a Gateway speaks HTTP and says nothing.
//
// It has a queue of its own, so that a policy that is deleted is made again at
// once, and not after the rounds of the APIs.

const (
	// SecurePort is the name of the port of a Service of Varco that is encrypted.
	SecurePort = "https"
	// authorityKey is where the Gateway API looks for authorities.
	authorityKey = "ca.crt"

	// startedAnnotation says since when the Gateways call the service encrypted.
	// From then on nothing waits for it any more.
	startedAnnotation = "varcogateway.dev/encrypted-since"
	// changedAnnotation is when an authority took the place of another, which is
	// trusted for keepAuthority more.
	changedAnnotation = "varcogateway.dev/authority-changed"
	// lostAnnotation is when the policy was last found missing.
	lostAnnotation = "varcogateway.dev/policy-missing"

	// keepAuthority is how long an authority that was replaced stays trusted: the
	// service goes on for a while with a certificate of it.
	keepAuthority = time.Hour
	// tellLost is how long the panel says that the policy was missing.
	tellLost = 7 * 24 * time.Hour
	// lookAtSecrets is how often the Secrets are read: they are not watched. It is
	// less than the service waits before it uses a new certificate.
	lookAtSecrets = 30 * time.Second
	// startAgain is how soon to look again until the service can be called.
	startAgain = 2 * time.Second
)

// Secured is a service of Varco that the Gateways call encrypted.
type Secured struct {
	// Service is in the namespace of Varco, and Port is that of its SecurePort.
	Service string
	Port    int32
	// Certificate is the Secret the service takes its certificate from.
	Certificate string
	// Authority is the Secret with the authority of Varco. When it is empty the
	// certificate is the Operator's: Varco only reads it.
	Authority string
	// Sent is what the Gateways send it, for who reads what happened: "Keys" when empty.
	Sent string
	// Callers is for a service that answers only Varco, which proves who it is with a
	// certificate of the authority: the service finds the authority in the ca.crt of
	// its Secret.
	Callers bool
	// NoPolicy is for one whose Gateways are told of the encryption elsewhere, and need
	// no BackendTLSPolicy.
	NoPolicy bool
}

func (s Secured) sent() string { return cmp.Or(s.Sent, "Keys") }

// Trust is the ConfigMap with the authorities to trust.
func (s Secured) Trust() string { return s.trust() }

// Host is the name in the certificate.
func (s Secured) Host(namespace string) string { return s.host(namespace) }

func (s Secured) trust() string { return s.Service + "-ca" }

// host is the name the Gateways ask the certificate for.
func (s Secured) host(namespace string) string { return s.Service + "." + namespace + ".svc" }

// encrypted is what is known of the calls to a service.
type encrypted struct {
	// started is set once they can be made: it is never taken back.
	started bool
	// reason is one of the reasons of ConditionKeysEncrypted, empty until the
	// service was looked at.
	reason, message string
}

// Encryption is what the controllers know of the services of Varco that the
// Gateways call.
type Encryption struct {
	services []Secured

	mu      sync.Mutex
	states  map[string]encrypted
	changed chan struct{}
	lost    map[string]func(context.Context)
}

// NewEncryption returns the record of the services given.
func NewEncryption(services ...Secured) *Encryption {
	return &Encryption{services: services, states: map[string]encrypted{}, changed: make(chan struct{}), lost: map[string]func(context.Context){}}
}

// WhenLost calls do when what encrypts the calls to a service was missing, or is not in
// effect. It is to be called before the controllers start.
func (e *Encryption) WhenLost(service string, do func(context.Context)) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.lost[service] = do
}

func (e *Encryption) tellLost(ctx context.Context, service string) {
	e.mu.Lock()
	do := e.lost[service]
	e.mu.Unlock()
	if do != nil {
		do(ctx)
	}
}

func (e *Encryption) of(service string) encrypted {
	if e == nil {
		return encrypted{}
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.states[service]
}

func (e *Encryption) set(service string, s encrypted) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.states[service] == s {
		return
	}
	e.states[service] = s
	close(e.changed)
	e.changed = make(chan struct{})
}

// Changed is closed at the next change of what is known.
func (e *Encryption) Changed() <-chan struct{} {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.changed
}

// unencrypted is the wait of an API for the service that its Gateway calls, nil
// when there is nothing to wait for. Only the first time: what is written then
// calls the service encrypted, and stays closed if it cannot.
func (r *reconciler) unencrypted(c driver.Capabilities) *outcome {
	if c.Service == "" {
		return nil
	}
	s := r.options.Encryption.of(c.Service)
	if s.started {
		return nil
	}
	message := "Waiting for the encrypted connection to the Service " + c.Service + ": its certificate, and a pod that answers with it."
	if s.reason != "" && s.reason != v1alpha1.ConditionReasonEncrypted {
		message = "Waiting for the encrypted connection to the Service " + c.Service + ". " + s.message
	}
	w := waiting(message)
	w.after = startAgain
	return &w
}

// encryptionCondition tells how the Keys of an API reach the service that checks
// them. Nil for an API that sends none.
func (r *reconciler) encryptionCondition(api *v1alpha1.Api) *metav1.Condition {
	address := api.Spec.Deployed.Address
	if address == nil || address.Gateway == nil || api.Spec.Deployed.Protection == v1alpha1.ProtectionPublic {
		return nil
	}
	gateway, ok := r.options.Gateways.Get(string(address.Gateway.Namespace), address.Gateway.Name)
	if !ok || gateway.Capabilities.Service == "" {
		return nil
	}
	s := r.options.Encryption.of(gateway.Capabilities.Service)
	if s.reason == "" {
		return nil
	}
	status := metav1.ConditionTrue
	if s.reason == v1alpha1.ConditionReasonPolicyNotInPlace || s.reason == v1alpha1.ConditionReasonInvalid {
		status = metav1.ConditionFalse
	}
	return &metav1.Condition{Type: v1alpha1.ConditionKeysEncrypted, Status: status, Reason: s.reason, Message: s.message}
}

type encryptionReconciler struct {
	r *reconciler
}

// NewEncryptionReconciler returns what keeps the calls to the services of
// Options.Encryption encrypted. Each request names one of them.
func NewEncryptionReconciler(cluster client.Client, o Options) reconcile.Reconciler {
	return &encryptionReconciler{r: &reconciler{cluster: cluster, options: withLogger(o)}}
}

// Reconcile looks after one service.
func (e *encryptionReconciler) Reconcile(ctx context.Context, request reconcile.Request) (reconcile.Result, error) {
	known := e.r.options.Encryption
	i := slices.IndexFunc(known.services, func(s Secured) bool { return s.Service == request.Name })
	if i < 0 || request.Namespace != e.r.options.Namespace {
		return reconcile.Result{}, nil
	}
	service := known.services[i]
	state, err := e.keep(ctx, service, known.of(service.Service))
	switch {
	case apierrors.IsConflict(err) || apierrors.IsAlreadyExists(err):
		return reconcile.Result{RequeueAfter: lostRace}, nil
	case err != nil:
		// The details stay in the log.
		state.reason, state.message = v1alpha1.ConditionReasonPolicyNotInPlace,
			"Varco could not read or write what encrypts the calls to it; the log of Varco says why. It tries again."
	}
	if before := known.of(service.Service); before.reason != state.reason && state.reason != v1alpha1.ConditionReasonEncrypted && err == nil {
		e.r.options.Logger.WarnContext(ctx, "encryption of the calls from the Gateways", "service", service.Service, "reason", state.reason, "message", state.message)
	}
	known.set(service.Service, state)
	if err != nil {
		return reconcile.Result{}, err
	}
	if !state.started {
		return reconcile.Result{RequeueAfter: startAgain}, nil
	}
	return reconcile.Result{RequeueAfter: lookAtSecrets}, nil
}

// finding is something to tell. Of several the first is told.
type finding struct{ reason, message string }

// keep brings what encrypts the calls to a service up to date, in the order that
// never leaves a Gateway with a certificate it was not told to trust: the
// authority, the ConfigMap, the certificate, the policy.
func (e *encryptionReconciler) keep(ctx context.Context, s Secured, state encrypted) (encrypted, error) {
	var service corev1.Service
	exists, err := e.r.find(ctx, s.Service, &service)
	if err != nil {
		return state, err
	}
	if !exists {
		state.reason, state.message = v1alpha1.ConditionReasonPolicyNotInPlace, "The Service "+s.Service+" does not exist."
		return state, nil
	}
	owner := metav1.OwnerReference{APIVersion: "v1", Kind: "Service", Name: service.Name, UID: service.UID}

	var issuer *authority.Authority
	var trusted []byte
	var certificate *finding
	if s.Authority != "" {
		if issuer, certificate, err = e.authority(ctx, s); err != nil {
			return state, err
		}
		if issuer != nil {
			trusted = issuer.Certificate
		}
	} else if trusted, certificate, err = e.given(ctx, s); err != nil {
		return state, err
	}

	trust, err := e.trust(ctx, s, owner, trusted)
	if err != nil {
		return state, err
	}
	if issuer != nil {
		if certificate, err = e.certificate(ctx, s, issuer, trust); err != nil {
			return state, err
		}
	}
	if trust == nil {
		// Nothing to trust yet, and so nothing to ask for.
		if certificate != nil {
			state.reason, state.message = certificate.reason, certificate.message
		}
		return state, nil
	}
	state.started = state.started || trust.Annotations[startedAnnotation] != ""

	notes := map[string]string{}
	now, since := e.r.now(), trust.CreationTimestamp.Time
	var refused *finding
	if !s.NoPolicy {
		policy, lost, err := e.policy(ctx, s, owner, state.started)
		if err != nil {
			return state, err
		}
		since = policy.CreationTimestamp.Time
		if lost {
			e.r.options.Logger.WarnContext(ctx, "the BackendTLSPolicy was missing and is made again: "+s.sent()+" sent meanwhile travelled in clear", "policy", s.Service)
			notes[lostAnnotation] = now.UTC().Format(time.RFC3339)
		}
		if refused, err = e.refused(ctx, s, policy); err != nil {
			return state, err
		}
		if lost || state.started && refused != nil {
			e.r.options.Encryption.tellLost(ctx, s.Service)
		}
	}
	if !state.started && refused == nil && (certificate == nil || certificate.reason != v1alpha1.ConditionReasonInvalid) &&
		now.Sub(since) >= e.r.options.Settle {
		found, err := endpoints.Look(ctx, e.r.cluster, e.r.options.Namespace, s.Service, s.Port)
		if err != nil {
			return state, err
		}
		if found == endpoints.Ready {
			notes[startedAnnotation] = now.UTC().Format(time.RFC3339)
			state.started = true
		}
	}
	if state.started && trust.Annotations[startedAnnotation] == "" {
		notes[startedAnnotation] = now.UTC().Format(time.RFC3339)
	}
	if err := e.note(ctx, trust, notes); err != nil {
		return state, err
	}

	state.reason, state.message = v1alpha1.ConditionReasonEncrypted, "The Gateways send the "+s.sent()+" to the Service "+s.Service+" over TLS."
	at, err := time.Parse(time.RFC3339, trust.Annotations[lostAnnotation])
	switch {
	case refused != nil:
		state.reason, state.message = refused.reason, refused.message
	case certificate != nil && certificate.reason == v1alpha1.ConditionReasonInvalid:
		state.reason, state.message = certificate.reason, certificate.message
	case err == nil && now.Sub(at) < tellLost:
		state.reason = v1alpha1.ConditionReasonPolicyWasMissing
		state.message = fmt.Sprintf("The BackendTLSPolicy %s was missing on %s, and Varco made it again. "+
			"%s sent while it was missing travelled in clear inside the cluster, and those requests were refused.", s.Service, at.UTC().Format(dateLayout), s.sent())
	case certificate != nil:
		state.reason, state.message = certificate.reason, certificate.message
	}
	return state, nil
}

// secret reads one of the two Secrets. Varco cannot make one, because a
// permission to create cannot be limited to a name.
func (e *encryptionReconciler) secret(ctx context.Context, name string) (*corev1.Secret, *finding, error) {
	var secret corev1.Secret
	exists, err := e.r.find(ctx, name, &secret)
	if err != nil {
		return nil, nil, err
	}
	if !exists {
		return nil, &finding{v1alpha1.ConditionReasonInvalid, "The Secret " + name + " does not exist: the certificate cannot be renewed."}, nil
	}
	return &secret, nil, nil
}

func (e *encryptionReconciler) write(ctx context.Context, secret *corev1.Secret, pair authority.Pair, callers []byte) error {
	secret.Data = map[string][]byte{corev1.TLSCertKey: pair.Certificate, corev1.TLSPrivateKeyKey: pair.Key}
	if len(callers) > 0 {
		secret.Data[authorityKey] = callers
	}
	if err := e.r.cluster.Update(ctx, secret); err != nil {
		return fmt.Errorf("write the Secret %s: %w", secret.Name, err)
	}
	return nil
}

func pairOf(secret *corev1.Secret) authority.Pair {
	return authority.Pair{Certificate: secret.Data[corev1.TLSCertKey], Key: secret.Data[corev1.TLSPrivateKeyKey]}
}

// authority reads the authority of Varco, or makes one.
func (e *encryptionReconciler) authority(ctx context.Context, s Secured) (*authority.Authority, *finding, error) {
	secret, problem, err := e.secret(ctx, s.Authority)
	if err != nil || problem != nil {
		return nil, problem, err
	}
	now := e.r.now()
	found, err := authority.Load(pairOf(secret), now)
	if err == nil {
		return found, nil, nil
	}
	if len(secret.Data) > 0 {
		e.r.options.Logger.WarnContext(ctx, "the internal authority is replaced", "secret", s.Authority, "why", err)
	}
	made, err := authority.New(now)
	if err != nil {
		return nil, nil, err
	}
	return made, nil, e.write(ctx, secret, made.Pair, nil)
}

// certificate renews the certificate of a service when it is time.
func (e *encryptionReconciler) certificate(ctx context.Context, s Secured, issuer *authority.Authority, trust *corev1.ConfigMap) (*finding, error) {
	secret, problem, err := e.secret(ctx, s.Certificate)
	if err != nil || problem != nil {
		return problem, err
	}
	now, host := e.r.now(), s.host(e.r.options.Namespace)
	var callers []byte
	if s.Callers && trust != nil {
		callers = []byte(trust.Data[authorityKey])
	}
	pair := pairOf(secret)
	good := issuer.Good(pair, host, now)
	if good && bytes.Equal(secret.Data[authorityKey], callers) {
		return nil, nil
	}
	if !good {
		if pair, err = issuer.Issue(now, host); err != nil {
			return nil, err
		}
	}
	if err := e.write(ctx, secret, pair, callers); err != nil || good {
		return nil, err
	}
	e.r.options.Logger.InfoContext(ctx, "certificate issued", "service", s.Service, "secret", s.Certificate)
	return nil, nil
}

// given reads the certificate of the Operator, and the authority to trust.
func (e *encryptionReconciler) given(ctx context.Context, s Secured) ([]byte, *finding, error) {
	secret, problem, err := e.secret(ctx, s.Certificate)
	if err != nil {
		return nil, nil, err
	}
	if problem != nil {
		problem.message = "The Secret " + s.Certificate + ", which the configuration names, does not exist."
		return nil, problem, nil
	}
	now, host := e.r.now(), s.host(e.r.options.Namespace)
	trusted := authority.Join(now, secret.Data[authorityKey])
	leaf, err := authority.Check(pairOf(secret), trusted, host, now)
	switch {
	case err != nil:
		return trusted, &finding{v1alpha1.ConditionReasonInvalid,
			fmt.Sprintf("The certificate in the Secret %s is not good for %s with the authority in its %s: %v.", s.Certificate, host, authorityKey, err)}, nil
	case expiry.Soon(leaf.NotBefore, leaf.NotAfter, now):
		return trusted, &finding{v1alpha1.ConditionReasonExpiringSoon,
			fmt.Sprintf("The certificate in the Secret %s, which you renew, expires on %s: from then on every Protected API refuses all requests.",
				s.Certificate, leaf.NotAfter.UTC().Format(dateLayout))}, nil
	}
	return trusted, nil, nil
}

// trust writes the authorities to trust. One that is replaced stays for a while:
// the service still answers with a certificate of it. Without any to trust it
// gives back what there is, nil if nothing.
func (e *encryptionReconciler) trust(ctx context.Context, s Secured, owner metav1.OwnerReference, wanted []byte) (*corev1.ConfigMap, error) {
	var m corev1.ConfigMap
	exists, err := e.r.find(ctx, s.trust(), &m)
	if err != nil {
		return nil, err
	}
	now := e.r.now()
	if !exists {
		if len(wanted) == 0 {
			return nil, nil
		}
		m = corev1.ConfigMap{
			ObjectMeta: metav1.ObjectMeta{Namespace: e.r.options.Namespace, Name: s.trust(), OwnerReferences: []metav1.OwnerReference{owner}},
			Data:       map[string]string{authorityKey: string(wanted)},
		}
		if err := e.r.cluster.Create(ctx, &m); err != nil {
			return nil, fmt.Errorf("create the ConfigMap %s: %w", m.Name, err)
		}
		return &m, nil
	}
	before := m.DeepCopy()
	m.OwnerReferences = []metav1.OwnerReference{owner}
	if len(wanted) > 0 {
		current := []byte(m.Data[authorityKey])
		all := authority.Join(now, wanted, current)
		changed, err := time.Parse(time.RFC3339, m.Annotations[changedAnnotation])
		switch {
		case bytes.Equal(all, wanted):
			// Nothing but what is wanted, or what has ended.
			delete(m.Annotations, changedAnnotation)
		case err != nil || !bytes.Contains(current, wanted):
			// An authority that is new, or one that nobody noted the end of.
			annotate(&m, changedAnnotation, now.UTC().Format(time.RFC3339))
		case now.Sub(changed) >= keepAuthority:
			all = wanted
			delete(m.Annotations, changedAnnotation)
		}
		m.Data = map[string]string{authorityKey: string(all)}
	}
	if equality.Semantic.DeepEqual(before, &m) {
		return &m, nil
	}
	if err := e.r.cluster.Update(ctx, &m); err != nil {
		return nil, fmt.Errorf("update the ConfigMap %s: %w", m.Name, err)
	}
	return &m, nil
}

func annotate(o client.Object, key, value string) {
	annotations := o.GetAnnotations()
	if annotations == nil {
		annotations = map[string]string{}
	}
	annotations[key] = value
	o.SetAnnotations(annotations)
}

// note writes what has to outlive this process on the ConfigMap.
func (e *encryptionReconciler) note(ctx context.Context, m *corev1.ConfigMap, notes map[string]string) error {
	if len(notes) == 0 {
		return nil
	}
	for key, value := range notes {
		annotate(m, key, value)
	}
	if err := e.r.cluster.Update(ctx, m); err != nil {
		return fmt.Errorf("update the ConfigMap %s: %w", m.Name, err)
	}
	return nil
}

// policy is what tells the Gateways to call the service encrypted.
func (s Secured) policy(namespace string) gatewayv1.BackendTLSPolicySpec {
	return gatewayv1.BackendTLSPolicySpec{
		TargetRefs: []gatewayv1.LocalPolicyTargetReferenceWithSectionName{{
			LocalPolicyTargetReference: gatewayv1.LocalPolicyTargetReference{Kind: "Service", Name: gatewayv1.ObjectName(s.Service)},
			// Only this port: the others are not for the Gateways.
			SectionName: new(gatewayv1.SectionName(SecurePort)),
		}},
		Validation: gatewayv1.BackendTLSPolicyValidation{
			CACertificateRefs: []gatewayv1.LocalObjectReference{{Kind: "ConfigMap", Name: gatewayv1.ObjectName(s.trust())}},
			Hostname:          gatewayv1.PreciseHostname(s.host(namespace)),
		},
	}
}

// InPlace tells, from the cluster alone, whether the Gateways can call a service and do
// it encrypted. It is for the replicas that do not look after it.
func (s Secured) InPlace(ctx context.Context, cluster client.Reader, namespace string) (bool, error) {
	var trust corev1.ConfigMap
	if err := cluster.Get(ctx, client.ObjectKey{Namespace: namespace, Name: s.trust()}, &trust); err != nil {
		return false, client.IgnoreNotFound(err)
	}
	if trust.Annotations[startedAnnotation] == "" || trust.Data[authorityKey] == "" {
		return false, nil
	}
	if s.NoPolicy {
		return true, nil
	}
	var own gatewayv1.BackendTLSPolicy
	if err := cluster.Get(ctx, client.ObjectKey{Namespace: namespace, Name: s.Service}, &own); err != nil {
		return false, client.IgnoreNotFound(err)
	}
	if !equality.Semantic.DeepEqual(own.Spec, s.policy(namespace)) {
		return false, nil
	}
	refused, err := refusedPolicy(ctx, cluster, namespace, s, &own)
	return err == nil && refused == nil, err
}

// policy writes the BackendTLSPolicy of a service. It tells whether, where there
// should have been one, there was none or it was about something else: the
// Gateways then spoke in clear.
func (e *encryptionReconciler) policy(ctx context.Context, s Secured, owner metav1.OwnerReference, expected bool) (*gatewayv1.BackendTLSPolicy, bool, error) {
	spec := s.policy(e.r.options.Namespace)
	var p gatewayv1.BackendTLSPolicy
	exists, err := e.r.find(ctx, s.Service, &p)
	if err != nil {
		return nil, false, err
	}
	if !exists {
		p = gatewayv1.BackendTLSPolicy{
			ObjectMeta: metav1.ObjectMeta{Namespace: e.r.options.Namespace, Name: s.Service, OwnerReferences: []metav1.OwnerReference{owner}},
			Spec:       spec,
		}
		if err := e.r.cluster.Create(ctx, &p); err != nil {
			return nil, false, fmt.Errorf("create the BackendTLSPolicy %s: %w", s.Service, err)
		}
		return &p, expected, nil
	}
	aside := expected && !equality.Semantic.DeepEqual(p.Spec.TargetRefs, spec.TargetRefs)
	owners := []metav1.OwnerReference{owner}
	if equality.Semantic.DeepEqual(p.Spec, spec) && equality.Semantic.DeepEqual(p.OwnerReferences, owners) {
		return &p, false, nil
	}
	p.Spec, p.OwnerReferences = spec, owners
	if err := e.r.cluster.Update(ctx, &p); err != nil {
		return nil, false, fmt.Errorf("update the BackendTLSPolicy %s: %w", s.Service, err)
	}
	return &p, aside, nil
}

// refused tells why the policy of Varco is not the one in effect: another, older,
// is about the same port, or a Gateway does not accept it.
func (e *encryptionReconciler) refused(ctx context.Context, s Secured, own *gatewayv1.BackendTLSPolicy) (*finding, error) {
	return refusedPolicy(ctx, e.r.cluster, e.r.options.Namespace, s, own)
}

func refusedPolicy(ctx context.Context, cluster client.Reader, namespace string, s Secured, own *gatewayv1.BackendTLSPolicy) (*finding, error) {
	var list gatewayv1.BackendTLSPolicyList
	if err := cluster.List(ctx, &list, client.InNamespace(namespace)); err != nil {
		return nil, fmt.Errorf("list the BackendTLSPolicies: %w", err)
	}
	for _, other := range list.Items {
		about := slices.ContainsFunc(other.Spec.TargetRefs, func(t gatewayv1.LocalPolicyTargetReferenceWithSectionName) bool {
			// One about the whole Service gives way to one about a port.
			return t.Group == "" && t.Kind == "Service" && string(t.Name) == s.Service && t.SectionName != nil && *t.SectionName == SecurePort
		})
		older := other.CreationTimestamp.Before(&own.CreationTimestamp) ||
			other.CreationTimestamp.Equal(&own.CreationTimestamp) && other.Name < own.Name
		if other.Name != own.Name && about && older {
			return &finding{v1alpha1.ConditionReasonPolicyNotInPlace, fmt.Sprintf(
				"The BackendTLSPolicy %s, which is not of Varco, is older and takes the place of %s. Delete it.", other.Name, own.Name)}, nil
		}
	}
	for _, a := range own.Status.Ancestors {
		c := meta.FindStatusCondition(a.Conditions, string(gatewayv1.PolicyConditionAccepted))
		if c != nil && c.Status == metav1.ConditionFalse && c.ObservedGeneration >= own.Generation {
			return &finding{v1alpha1.ConditionReasonPolicyNotInPlace, fmt.Sprintf(
				"The Gateway %s does not accept the BackendTLSPolicy %s: %s", a.AncestorRef.Name, own.Name, c.Message)}, nil
		}
	}
	return nil, nil
}

// setUpEncryption starts what looks after the services.
func setUpEncryption(manager ctrl.Manager, uncached client.Client, o Options) error {
	if o.Encryption == nil || len(o.Encryption.services) == 0 {
		return nil
	}
	every := func() []reconcile.Request {
		var all []reconcile.Request
		for _, s := range o.Encryption.services {
			all = append(all, reconcile.Request{NamespacedName: types.NamespacedName{Namespace: o.Namespace, Name: s.Service}})
		}
		return all
	}
	maps := &unstructured.Unstructured{} // as the drivers watch them, so that they are kept once
	maps.SetGroupVersionKind(keysmap.GVK)
	one := ctrl.NewControllerManagedBy(manager).Named("encryption").
		Watches(maps, handler.EnqueueRequestsFromMapFunc(func(_ context.Context, m client.Object) []reconcile.Request {
			if slices.ContainsFunc(o.Encryption.services, func(s Secured) bool { return s.trust() == m.GetName() }) {
				return every()
			}
			return nil
		})).
		// The first look, whatever there is.
		WatchesRawSource(source.Func(func(_ context.Context, queue workqueue.TypedRateLimitingInterface[reconcile.Request]) error {
			for _, request := range every() {
				queue.Add(request)
			}
			return nil
		}))
	kind := schema.GroupVersionKind{Group: gatewayv1.GroupName, Version: "v1", Kind: "BackendTLSPolicy"}
	// Where no service needs one, Varco has no permission on them either, and a watch
	// that is refused keeps the controller from starting.
	needed := slices.ContainsFunc(o.Encryption.services, func(s Secured) bool { return !s.NoPolicy })
	if _, err := manager.GetRESTMapper().RESTMapping(kind.GroupKind(), kind.Version); err == nil && needed {
		one = one.Watches(&gatewayv1.BackendTLSPolicy{}, handler.EnqueueRequestsFromMapFunc(
			func(context.Context, client.Object) []reconcile.Request { return every() }))
	}
	if err := one.WithOptions(ctrloptions.Options{MaxConcurrentReconciles: 1}).
		Complete(NewEncryptionReconciler(uncached, o)); err != nil {
		return fmt.Errorf("set up the encryption of the calls to Varco: %w", err)
	}
	return nil
}
