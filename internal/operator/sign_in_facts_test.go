package operator

import (
	"testing"
	"time"
)

func TestSignInFactsCountAdmins(t *testing.T) {
	m, _, _ := fixture(t)
	if got := m.SignInFacts(); got != (SignInFacts{}) {
		t.Fatalf("a new panel: %+v", got)
	}

	f := adminsFixture(t)
	if got := f.m.SignInFacts(); got != (SignInFacts{Admins: 1, SecondStep: 1}) {
		t.Fatalf("one admin: %+v", got)
	}
	// A login that waits behind its link is no admin yet, and is counted only
	// while the link works.
	f.link(t, f.admin, "second", "add")
	if got := f.m.SignInFacts(); got != (SignInFacts{Admins: 1, SecondStep: 1, LinksOpen: 1}) {
		t.Fatalf("a link waits: %+v", got)
	}
	f.clock.now = f.clock.now.Add(25 * time.Hour)
	if got := f.m.SignInFacts(); got != (SignInFacts{Admins: 1, SecondStep: 1}) {
		t.Fatalf("the link ended: %+v", got)
	}
	// The count reads the record: a second step that is missing is not
	// counted, and a passkey is one.
	f.m.adminMu.Lock()
	f.m.admins.Admins[0].TOTP = adminTOTP{}
	f.m.adminMu.Unlock()
	if got := f.m.SignInFacts(); got.Admins != 1 || got.SecondStep != 0 {
		t.Fatalf("no second step: %+v", got)
	}
	f.m.adminMu.Lock()
	f.m.admins.Admins[0].Passkeys = []passkeyRecord{{}}
	f.m.adminMu.Unlock()
	if got := f.m.SignInFacts(); got.SecondStep != 1 || got.Passkey != 1 {
		t.Fatalf("a passkey: %+v", got)
	}
}

func TestSignInFactsCountTokens(t *testing.T) {
	clock := time.Date(2026, 10, 1, 9, 0, 0, 0, time.UTC)
	m, h, cookie, s := tokenFixture(t, &clock)
	for _, body := range []string{
		`{"name":"used","expires_in_days":365}`,
		`{"name":"unused","expires_in_days":365}`,
		`{"name":"short","expires_in_days":30}`,
	} {
		createToken(t, h, cookie, s.CSRFToken, body)
	}
	if got := m.SignInFacts(); got.Tokens != 3 || got.TokensIdle != 0 {
		t.Fatalf("new tokens: %+v", got)
	}
	clock = clock.Add(TokenIdleAfter)
	used := clock.Add(-time.Hour)
	m.tokenMu.Lock()
	for i := range m.tokens.Tokens {
		if m.tokens.Tokens[i].Name == "used" {
			m.tokens.Tokens[i].LastUsedAt = &used
		}
	}
	m.tokenMu.Unlock()
	// The short one has ended and the used one was used: one is idle.
	if got := m.SignInFacts(); got.Tokens != 2 || got.TokensIdle != 1 {
		t.Fatalf("after %s: %+v", TokenIdleAfter, got)
	}
}
