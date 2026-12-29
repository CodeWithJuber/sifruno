package main

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"sifruno/internal/acme"
	"sifruno/internal/hostaccounts"
)

// The renewal loop sees a site's aliases and what its certificate names,
// as the broker's account list reports them.
func TestCertificateSiteCarriesAliasesAndNames(t *testing.T) {
	id := strings.Repeat("a", 32)
	a := hostaccounts.Account{
		ID: id, Domain: "example.com", Revision: 6, State: "active",
		Certificate: hostaccounts.CertificateState{NotAfter: 1800000000, Fingerprint: strings.Repeat("ab", 32), Names: "example.com,www.example.com"},
		SiteDomains: &hostaccounts.SiteDomainsSummary{Aliases: []string{"shop.example.com", "www.example.com"}, Redirects: 2},
	}
	s := certificateSite(a)
	if s.AccountID != id || s.Domain != "example.com" || s.Revision != 6 || !s.Active || s.Live || !s.NotAfter.Equal(time.Unix(1800000000, 0)) {
		t.Fatalf("site %+v", s)
	}
	if !slices.Equal(s.Aliases, []string{"shop.example.com", "www.example.com"}) || !slices.Equal(s.Covered, []string{"example.com", "www.example.com"}) {
		t.Fatalf("aliases %q, covered %q", s.Aliases, s.Covered)
	}
	// A suspended account with no certificate and no aliases.
	bare := certificateSite(hostaccounts.Account{ID: id, Domain: "example.com", Revision: 2, State: "suspended"})
	if bare.Active || bare.Live || bare.Aliases != nil || bare.Covered != nil || !bare.NotAfter.IsZero() {
		t.Fatalf("bare site %+v", bare)
	}
}

// A site is live, so the renewal loop may ask its first certificate, only
// when the broker would install one: the account is active, its PHP is on
// and its site folder is as the broker recorded it.
func TestCertificateSiteIsLiveOnlyWhenTheBrokerTakesACertificate(t *testing.T) {
	live := hostaccounts.Account{ID: strings.Repeat("b", 32), Domain: "example.com", Revision: 3, State: "active", Web: hostaccounts.WebState{PHPVersion: "8.3", QuotaMiB: 1024}}
	if s := certificateSite(live); !s.Active || !s.Live {
		t.Fatalf("live site %+v", s)
	}
	for name, change := range map[string]func(*hostaccounts.Account){
		"suspended":      func(a *hostaccounts.Account) { a.State = "suspended" },
		"recovery":       func(a *hostaccounts.Account) { a.State = "recovery_required" },
		"no PHP":         func(a *hostaccounts.Account) { a.Web = hostaccounts.WebState{} },
		"folder changed": func(a *hostaccounts.Account) { a.SiteFolderChanged = true },
	} {
		a := live
		change(&a)
		if s := certificateSite(a); s.Live {
			t.Errorf("%s: live %+v", name, s)
		}
	}
}

// changingBroker holds one account at a revision; answers are what
// SetCertificate says at the expected one, in turn.
type changingBroker struct {
	hostaccounts.Service
	revision uint64
	answers  []error
	listErr  error
	asked    []uint64
}

func (b *changingBroker) List(context.Context) ([]hostaccounts.Account, error) {
	return []hostaccounts.Account{{ID: "other", Revision: 99}, {ID: "site", Revision: b.revision}}, b.listErr
}

func (b *changingBroker) SetCertificate(_ context.Context, id string, in hostaccounts.CertificateInput, _ string) (hostaccounts.CertificateResult, error) {
	b.asked = append(b.asked, in.ExpectedRevision)
	if id != "site" || in.CertPEM != "chain" || in.KeyPEM != "key" {
		return hostaccounts.CertificateResult{}, hostaccounts.ErrInvalid
	}
	if in.ExpectedRevision != b.revision {
		return hostaccounts.CertificateResult{}, hostaccounts.ErrConflict
	}
	var err error
	if len(b.answers) > 0 {
		err, b.answers = b.answers[0], b.answers[1:]
	}
	if err != nil {
		return hostaccounts.CertificateResult{}, err
	}
	b.revision++
	return hostaccounts.CertificateResult{Account: hostaccounts.Account{ID: id, Revision: b.revision}, Certificate: hostaccounts.CertificateState{NotAfter: 1800000000}}, nil
}

// A website changed while its certificate was ordered still gets it, and a
// refusal that is not about the certificate does not cost it a week.
func TestACertificateGoesOnAWebsiteChangedDuringItsOrder(t *testing.T) {
	for name, c := range map[string]struct {
		broker changingBroker // the order was for revision 4
		want   error          // nil: installed
		notNow bool
		asked  []uint64
	}{
		"unchanged":                    {changingBroker{revision: 4}, nil, false, []uint64{4}},
		"changed":                      {changingBroker{revision: 5}, nil, false, []uint64{4, 5}},
		"changed, no longer fits":      {changingBroker{revision: 5, answers: []error{hostaccounts.ErrCertificateRejected}}, hostaccounts.ErrCertificateRejected, true, []uint64{4, 5}},
		"changed, web server refuses":  {changingBroker{revision: 5, answers: []error{hostaccounts.ErrWebRejected}}, hostaccounts.ErrWebRejected, false, []uint64{4, 5}},
		"busy":                         {changingBroker{revision: 4, answers: []error{hostaccounts.ErrConflict}}, hostaccounts.ErrConflict, true, []uint64{4}},
		"broker does not answer":       {changingBroker{revision: 4, answers: []error{hostaccounts.ErrUnavailable}}, hostaccounts.ErrUnavailable, true, []uint64{4}},
		"changed, list does not come":  {changingBroker{revision: 5, listErr: hostaccounts.ErrUnavailable}, hostaccounts.ErrConflict, true, []uint64{4}},
		"does not fit":                 {changingBroker{revision: 4, answers: []error{hostaccounts.ErrCertificateRejected}}, hostaccounts.ErrCertificateRejected, false, []uint64{4}},
		"the web server refuses it":    {changingBroker{revision: 4, answers: []error{hostaccounts.ErrWebRejected}}, hostaccounts.ErrWebRejected, false, []uint64{4}},
		"an operation to be recovered": {changingBroker{revision: 4, answers: []error{hostaccounts.ErrRecovery}}, hostaccounts.ErrRecovery, false, []uint64{4}},
	} {
		b := &c.broker
		revision, until, err := certificateInstaller(b).Install(t.Context(), "site", 4, []byte("chain"), []byte("key"))
		if c.want == nil && (err != nil || revision != b.revision || until.Unix() != 1800000000) {
			t.Errorf("%s: %d %v %v", name, revision, until, err)
		}
		if !errors.Is(err, c.want) || errors.Is(err, acme.ErrNotNow) != c.notNow || !slices.Equal(b.asked, c.asked) {
			t.Errorf("%s: %v, asked at %v", name, err, b.asked)
		}
	}
}
