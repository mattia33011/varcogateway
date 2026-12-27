// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package authority_test

import (
	"bytes"
	"slices"
	"testing"
	"time"

	"github.com/mattia33011/varcogateway/internal/authority"
	"github.com/mattia33011/varcogateway/internal/certtest"
)

const name = "varco-verifier.varco.svc"

func made(t *testing.T, now time.Time) *authority.Authority {
	t.Helper()
	a, err := authority.New(now)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func issued(t *testing.T, a *authority.Authority, now time.Time) authority.Pair {
	t.Helper()
	p, err := a.Issue(now, name)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestCertificatesAreRenewedLongBeforeTheirEnd(t *testing.T) {
	now := time.Now()
	a := made(t, now)
	p := issued(t, a, now)
	for _, c := range []struct {
		after time.Duration
		good  bool
	}{{0, true}, {29 * 24 * time.Hour, true}, {31 * 24 * time.Hour, false}, {91 * 24 * time.Hour, false}} {
		if got := a.Good(p, name, now.Add(c.after)); got != c.good {
			t.Errorf("after %s: good = %v", c.after, got)
		}
	}
	if a.Good(p, "another.varco.svc", now) {
		t.Error("good for another name")
	}
	if made(t, now).Good(p, name, now) {
		t.Error("good for another authority")
	}
	if a.Good(authority.Pair{Certificate: p.Certificate, Key: issued(t, a, now).Key}, name, now) {
		t.Error("good with the key of another certificate")
	}
	if a.Good(authority.Pair{}, name, now) {
		t.Error("nothing is good")
	}
}

func TestAnAuthorityIsReadAgainUntilItIsToBeReplaced(t *testing.T) {
	now := time.Now()
	a := made(t, now)
	again, err := authority.Load(a.Pair, now.Add(8*365*24*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if !a.Good(issued(t, again, now), name, now) {
		t.Error("what it issues once read again is not of the same authority")
	}
	for what, pair := range map[string]authority.Pair{
		"nothing": {}, "a certificate": issued(t, a, now),
		"the key of another": {Certificate: a.Certificate, Key: made(t, now).Key},
	} {
		if _, err := authority.Load(pair, now); err == nil {
			t.Errorf("%s was taken for an authority", what)
		}
	}
	if _, err := authority.Load(a.Pair, now.Add(9*365*24*time.Hour+time.Hour)); err == nil {
		t.Error("an authority about to end is still used")
	}
}

func TestCheck(t *testing.T) {
	now := time.Now()
	root := certtest.NewAuthority(t, "theirs")
	middle := root.Intermediate(t, "between")
	pair := func(l certtest.Leaf) authority.Pair { return authority.Pair{Certificate: l.Chain, Key: l.Key} }
	for what, c := range map[string]struct {
		pair authority.Pair
		good bool
	}{
		"good":            {pair(root.Issue(t, certtest.Options{Names: []string{name}})), true},
		"with a chain":    {pair(middle.Issue(t, certtest.Options{Names: []string{name}})), true},
		"expired":         {pair(root.Issue(t, certtest.Options{Names: []string{name}, NotAfter: now.Add(-time.Minute)})), false},
		"another name":    {pair(root.Issue(t, certtest.Options{Names: []string{"varco-verifier"}})), false},
		"of another":      {pair(certtest.NewAuthority(t, "x").Issue(t, certtest.Options{Names: []string{name}})), false},
		"without a chain": {pair(middle.Issue(t, certtest.Options{Names: []string{name}, WithoutIntermediates: true})), false},
	} {
		leaf, err := authority.Check(c.pair, root.PEM(), name, now)
		if (err == nil) != c.good || leaf == nil {
			t.Errorf("%s: %v", what, err)
		}
	}
	if _, err := authority.Check(pair(root.Issue(t, certtest.Options{Names: []string{name}})), nil, name, now); err == nil {
		t.Error("good for who trusts nobody")
	}
}

func TestJoin(t *testing.T) {
	now := time.Now()
	a, b := made(t, now).Certificate, made(t, now).Certificate
	if got := authority.Join(now, a, b, a); !bytes.Equal(got, slices.Concat(a, b)) {
		t.Errorf("joined:\n%s", got)
	}
	if got := authority.Join(now, []byte("not a certificate"), a); !bytes.Equal(got, a) {
		t.Errorf("with rubbish:\n%s", got)
	}
	if got := authority.Join(now.Add(authority.Life+time.Hour), a); len(got) != 0 {
		t.Errorf("one that has ended stays:\n%s", got)
	}
}
