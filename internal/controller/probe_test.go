// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package controller_test

import (
	"context"
	"sync"

	"github.com/mattia33011/varcogateway/internal/probe"
)

var (
	refusal     = probe.Result{Outcome: probe.Refused, Status: 401}
	openAnswer  = probe.Result{Outcome: probe.Answered, Status: 200}
	noAnswer    = probe.Result{Outcome: probe.Unreachable}
	notFoundYet = probe.Result{Outcome: probe.Unexpected, Status: 404}
)

// fakeProbe stands for the Gateway of the tests: it answers what a test says,
// and remembers what it was asked.
type fakeProbe struct {
	mu      sync.Mutex
	result  probe.Result
	targets []probe.Target
	// rule, when set, answers the targets it says it does; the rest get result.
	rule func(probe.Target) (probe.Result, bool)
	// certificate is what a handshake finds, nil for a good certificate.
	certificate *probe.CertificateResult
	handshakes  []probe.Target
}

// by sets what answers some targets and not others.
func (p *fakeProbe) by(rule func(probe.Target) (probe.Result, bool)) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.rule = rule
}

func (p *fakeProbe) Probe(_ context.Context, target probe.Target) probe.Result {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.targets = append(p.targets, target)
	if p.rule != nil {
		if result, ok := p.rule(target); ok {
			return result
		}
	}
	return p.result
}

func (p *fakeProbe) answer(result probe.Result) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.result = result
}

func (p *fakeProbe) asked() []probe.Target {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]probe.Target(nil), p.targets...)
}

// Certificate answers a handshake: by default the certificate is good.
func (p *fakeProbe) Certificate(_ context.Context, target probe.Target) probe.CertificateResult {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.handshakes = append(p.handshakes, target)
	if p.certificate != nil {
		return *p.certificate
	}
	return probe.CertificateResult{Reached: true}
}

// certify sets what a handshake finds, nil for a good certificate.
func (p *fakeProbe) certify(result *probe.CertificateResult) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.certificate = result
}

func (p *fakeProbe) handshaken() []probe.Target {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]probe.Target(nil), p.handshakes...)
}
