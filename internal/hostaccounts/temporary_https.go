package hostaccounts

import (
	"context"
	"errors"
)

// Temporary https: a site that moved here without a certificate answers
// only on http until its domain points here, so visitors who use https, or a
// proxy that connects over https, reach nothing at the moment of the switch.
// This operation maps such a site on the HTTPS listener without a
// certificate of its own, so it is answered with the listener's self-signed
// certificate (olsweb Site.ListenerTLS), which browsers warn about.
//
// No certificate is made or recorded for the site: Account.Certificate stays
// empty, so the panel asks for a real one exactly as for any site without
// one, plain http is not redirected, and the real one takes over in the same
// render that installs it. The names mapped are the site's own domain and
// aliases from the broker's record at each render, so alias changes,
// suspend, resume, delete and the start need no step of their own.

// TemporaryHTTPSInput turns temporary https on for an account's live site.
type TemporaryHTTPSInput struct {
	ExpectedRevision uint64 `json:"expected_revision"`
	Reason           string `json:"reason"`
}

// TemporaryHTTPSService is implemented by the client; the broker serves it
// from its store.
type TemporaryHTTPSService interface {
	SetTemporaryHTTPS(ctx context.Context, id string, in TemporaryHTTPSInput, actor string) (Account, error)
}

func validTemporaryHTTPSInput(in TemporaryHTTPSInput, actor string) bool {
	return in.ExpectedRevision != 0 && validText(in.Reason, 500) && validText(actor, 120)
}

// SetTemporaryHTTPS asks the broker to answer https for a live site that has
// no certificate yet. A 409 conflict means the site has one, is not live or
// changed since expected_revision.
func (c *client) SetTemporaryHTTPS(ctx context.Context, id string, in TemporaryHTTPSInput, actor string) (Account, error) {
	if !idPattern.MatchString(id) || !validTemporaryHTTPSInput(in, actor) {
		return Account{}, ErrInvalid
	}
	var out Account
	// The change runs the web apply, which can take minutes on a busy host.
	err := c.send(ctx, c.slow, "POST", "/v1/accounts/"+id+"/temporary-https", struct {
		Input TemporaryHTTPSInput `json:"input"`
		Actor string              `json:"actor"`
	}{in, actor}, &out, maxResponseBytes)
	return out, err
}

// setTemporaryHTTPS installs the site list with the site on the HTTPS
// listener, and records that only once the config passed its test. It
// changes nothing on the account itself, so the revision stays and the
// journal has no row. A broker that stops between the two leaves the site in
// the config and not in the record, and the next render takes it out again.
// Asking again for a site that has it installs the list again.
func (s *store) setTemporaryHTTPS(ctx context.Context, id string, in TemporaryHTTPSInput, actor string) (Account, error) {
	if snapshotReentry(ctx, s) {
		return Account{}, ErrConflict
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if !idPattern.MatchString(id) || !validTemporaryHTTPSInput(in, actor) {
		return Account{}, ErrInvalid
	}
	if s.web == nil {
		return Account{}, ErrUnavailable
	}
	items, err := s.mutationReady(ctx)
	if err != nil {
		return Account{}, err
	}
	index := -1
	for i, item := range items {
		if item.Account.ID == id {
			index = i
			break
		}
	}
	if index < 0 {
		return Account{}, ErrNotFound
	}
	r := items[index]
	// It never stands in for a certificate the site already has, expired
	// or not.
	if r.Account.Revision != in.ExpectedRevision || r.Account.State != "active" || !r.Web.enabled() || s.installing[id] || r.TLS.installed() {
		return Account{}, ErrConflict
	}
	if s.native.Verify(ctx, r) != nil {
		return Account{}, ErrConflict
	}
	r.TemporaryHTTPS = true
	next := append([]record(nil), items...)
	next[index] = r
	switch e := s.applySites(ctx, next, id); {
	case errors.Is(e, ErrWebRejected):
		return Account{}, ErrWebRejected
	case e != nil:
		logFailure("temporary_https", id, "site list", e)
		return Account{}, ErrUnavailable
	}
	if e := s.save(r); e != nil {
		return Account{}, ErrRecovery
	}
	account := withWeb(r)
	account.TemporaryHTTPS = true
	return account, nil
}
