package api

import (
	"context"
	"errors"
	"log"
	"net/http"
	"slices"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"sifruno/internal/acme"
	"sifruno/internal/hostaccounts"
	"sifruno/internal/owncert"
)

// A website's own certificate: one its owner bought elsewhere, or got from
// their own authority, installed on the website's Domains and SSL page by
// an admin or the website's customer. The panel reads the pasted chain and
// key first (owncert.Check), so each refusal says in plain words what is
// wrong; then the account broker's certificate operation checks them again
// and installs them, as it installs a Let's Encrypt certificate. The key
// goes from the request to the broker and nowhere else: it is not stored,
// logged, put in the activity record or answered, and the handler drops
// its copies once the broker has answered. Go cannot wipe a string, so the
// request's own text lives until it is collected; the key's bytes the
// panel made itself are cleared.
//
// The panel remembers which installed certificate is the website's own
// (owncert.Store, by the leaf's fingerprint), so its certificate manager
// neither renews nor replaces it, also once it has expired: the page and
// the server's alerts say when it ends, and the owner installs a new one
// or goes back to a free certificate. "Go back to a free certificate"
// keeps the own certificate in place until the manager has installed a
// free one.

const (
	ownCertificateAction  = "own-certificate"
	freeCertificateAction = "free-certificate"
	// maxOwnCertificateBody fits a chain and a key at the broker's 64 KiB
	// each with their line breaks escaped, and the revision.
	maxOwnCertificateBody = 160 << 10
)

type ownCertificateBody struct {
	Certificate      string `json:"certificate" doc:"The certificate chain in PEM form: the website's certificate and its authority's intermediate certificates, in any order. Text around the blocks, such as the lines openssl prints, is passed over. At most 64 KB."`
	PrivateKey       string `json:"private_key" doc:"The certificate's private key in PEM form, without a passphrase: an RSA key of 2048 to 4096 bits, or an ECDSA P-256 or P-384 key. At most 64 KB. Sent to the Panel helper only; never stored by the panel, logged or answered."`
	ExpectedRevision uint64 `json:"expected_revision" minimum:"1" doc:"The revision the site entry had."`
}
type ownCertificateInput struct {
	AccountID string `path:"account_id"`
	Body      ownCertificateBody
}
type freeCertificateBody struct {
	ExpectedRevision uint64 `json:"expected_revision" minimum:"1" doc:"The revision the site entry had."`
}
type freeCertificateInput struct {
	AccountID string `path:"account_id"`
	Body      freeCertificateBody
}

// WebsiteOwnCertificate is a website's own certificate, in force now.
type WebsiteOwnCertificate struct {
	Names       []string `json:"names" doc:"The domains the certificate names, sorted."`
	Issuer      string   `json:"issuer" doc:"The authority that issued it, as the certificate names it."`
	Trusted     bool     `json:"trusted" doc:"True when the authority is one browsers trust, as this server's trust store does. False for the owner's own authority: visitors' browsers warn unless their devices trust it."`
	InstalledAt string   `json:"installed_at" doc:"When it was installed, RFC 3339."`
	FreeAsked   bool     `json:"free_asked" doc:"The owner asked to go back to a free certificate. This certificate stays in force until the panel has installed a free one."`
	NotNamed    []string `json:"not_named" doc:"The website's domains the certificate does not name: each is served over http only until a certificate names it. Empty when it names them all."`
}

const (
	ownCertificateNotSetUp  = "This server cannot keep a record of websites' own certificates, so nothing changed. Ask whoever runs this server to check the Sifruno service log."
	ownCertificateNotActive = "This website is suspended, so its certificate cannot change. Whoever runs this server can resume it."
	ownCertificateNotLive   = "The website is not served right now (its PHP is off or its folder changed), and a certificate goes only on a website that is served, so nothing changed. Its Settings page says what to put right."
	ownCertificateRejected  = "The web server's configuration test failed with this certificate, so nothing changed and the website keeps its certificate. Ask whoever runs this server to check the web server."
	ownCertificateNotKept   = "The panel could not write down that this certificate is the website's own, so nothing was installed. Check that this server has free disk space (Server health, Storage) and try again."
	ownCertificateNoMatch   = "The Panel helper found that the certificate does not fit this website now: its domains may have changed since the page was read, or the certificate ran out meanwhile. Nothing changed. Reload the page, then install it again."
	ownCertificateForm      = "The Panel helper refused the certificate or its key, so nothing changed. Check that both are the ones your certificate provider gave you, then try again."
	freeNotOwn              = "This website does not use its own certificate, so there is nothing to go back from. Its certificate comes from Let's Encrypt already, or it has none yet."
	freeNotSetUp            = "This server does not get free certificates (Let's Encrypt is not set up on it), so the website keeps its own certificate. Whoever runs this server can set certificates up."
)

var (
	ownCertificateNotSetUpNote = errors.New("the panel runs without its record of own certificates (Options.OwnCertificates)")
	freeNotSetUpNote           = errors.New("the panel runs without a certificate manager: install with --acme-email to turn Let's Encrypt on")
)

// registerOwnCertificate adds the two site actions, under the wizard's
// admission as the site page's other changes (websiteActionPath,
// wizardFields).
func registerOwnCertificate(a huma.API, o Options) {
	install := huma.Operation{OperationID: "install-website-own-certificate", Method: http.MethodPost, Path: "/api/v1/websites/sites/{account_id}/" + ownCertificateAction, MaxBodyBytes: maxOwnCertificateBody, BodyReadTimeout: 30 * time.Second, SkipValidateBody: true, SkipValidateParams: true}
	huma.Register(a, install, func(ctx context.Context, in *ownCertificateInput) (*websiteOutput, error) {
		chainText, keyText := in.Body.Certificate, in.Body.PrivateKey
		// The handler keeps no reference to the key past this point.
		in.Body.PrivateKey = ""
		site, account, err := ownCertificateTarget(ctx, o, in.AccountID, in.Body.ExpectedRevision)
		if err != nil {
			return nil, err
		}
		service, ok := o.Accounts.(hostaccounts.CertificateService)
		if !ok {
			return nil, huma.Error503ServiceUnavailable(websiteNoAnswer, errors.New("account service: no certificate operation; update Sifruno, then restart the Panel helper (sifruno-broker)"))
		}
		domains := append([]string{account.Domain}, siteAliases(account)...)
		cert, refusal := owncert.Check(chainText, keyText, domains, account.Domain, nil, time.Now())
		keyText = ""
		if refusal != nil {
			return nil, huma.Error422UnprocessableEntity(refusal.Why, errors.New("own certificate refused: "+refusal.Code))
		}
		defer clear(cert.KeyPEM)
		installed := account.Certificate.Fingerprint
		record := owncert.Record{Fingerprint: cert.Fingerprint, Issuer: cert.Issuer, Trusted: cert.Trusted, InstalledAt: time.Now(), By: siteActor(ctx)}
		if err := o.OwnCertificates.Add(account.ID, installed, record); err != nil {
			log.Printf("own certificates: %s: the record could not be written: %v", account.ID, err)
			return nil, huma.Error503ServiceUnavailable(ownCertificateNotKept, errors.New("own certificates: "+err.Error()))
		}
		changeCtx, cancel := context.WithTimeout(ctx, websiteChangeLimit)
		defer cancel()
		res, err := service.SetCertificate(changeCtx, account.ID, hostaccounts.CertificateInput{
			ExpectedRevision: account.Revision,
			CertPEM:          cert.ChainPEM,
			KeyPEM:           string(cert.KeyPEM),
			Reason:           "Own certificate installed on the website's page",
		}, siteActor(ctx))
		clear(cert.KeyPEM)
		if err != nil {
			// A refused install leaves the certificate installed before;
			// an answer that did not come may still have installed the new
			// one, whose record then stays until the next read settles it.
			if definiteRefusal(err) {
				settleOwn(o, account.ID, installed)
			}
			return nil, ownCertificateError(err)
		}
		settleOwn(o, account.ID, res.Certificate.Fingerprint)
		changed := res.Account
		if changed.SiteDomains == nil {
			changed.SiteDomains = account.SiteDomains
		}
		site.Revision = changed.Revision
		site.HTTPS = websiteHTTPS(changed, o.Certificates)
		site.Aliases, site.RedirectCount = websiteAliases(changed, o.Certificates)
		addOwnCertificate(&site, changed, []owncert.Record{record})
		return websiteAnswer(ctx, o, site, account.Web.QuotaMiB, websiteRedirects(ctx, o, site)), nil
	})
	free := huma.Operation{OperationID: "free-website-certificate", Method: http.MethodPost, Path: "/api/v1/websites/sites/{account_id}/" + freeCertificateAction, MaxBodyBytes: 4096, BodyReadTimeout: 5 * time.Second, SkipValidateBody: true, SkipValidateParams: true}
	huma.Register(a, free, func(ctx context.Context, in *freeCertificateInput) (*websiteOutput, error) {
		site, account, err := ownCertificateTarget(ctx, o, in.AccountID, in.Body.ExpectedRevision)
		if err != nil {
			return nil, err
		}
		if site.HTTPS.Own == nil {
			return nil, huma.Error409Conflict(freeNotOwn)
		}
		if o.Certificates == nil {
			return nil, huma.Error503ServiceUnavailable(freeNotSetUp, freeNotSetUpNote)
		}
		if err := o.OwnCertificates.AskFree(account.ID, account.Certificate.Fingerprint, time.Now()); err != nil {
			if errors.Is(err, owncert.ErrRecord) {
				return nil, huma.Error409Conflict(freeNotOwn)
			}
			log.Printf("own certificates: %s: going back to a free certificate could not be written: %v", account.ID, err)
			return nil, huma.Error503ServiceUnavailable(ownCertificateNotKept, errors.New("own certificates: "+err.Error()))
		}
		site.HTTPS.Own.FreeAsked = true
		site.Aliases, site.RedirectCount = websiteAliases(account, o.Certificates)
		// The certificate manager asks at once, in the background, as after
		// a domain change; a refused or failed attempt is asked again by
		// its renewal check, and the own certificate stays until then.
		s := certificateSiteOf(account)
		s.Replace = true
		certs := o.Certificates
		go func() {
			refreshCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), certificateRefreshLimit)
			defer cancel()
			_ = certs.Refresh(refreshCtx, s)
		}()
		return websiteAnswer(ctx, o, site, account.Web.QuotaMiB, websiteRedirects(ctx, o, site)), nil
	})
}

// ownCertificateTarget is a website whose certificate may change now: the
// panel keeps its record of own certificates, and the website is live at
// the revision the page had.
func ownCertificateTarget(ctx context.Context, o Options, id string, revision uint64) (Website, hostaccounts.Account, error) {
	site, account, err := findWebsite(ctx, o, id)
	if err != nil {
		return Website{}, hostaccounts.Account{}, err
	}
	switch {
	case site.State == partlyDeleted:
		return Website{}, hostaccounts.Account{}, huma.Error409Conflict(websitePartly)
	case o.OwnCertificates == nil:
		return Website{}, hostaccounts.Account{}, huma.Error503ServiceUnavailable(ownCertificateNotSetUp, ownCertificateNotSetUpNote)
	case revision == 0:
		return Website{}, hostaccounts.Account{}, huma.Error422UnprocessableEntity(websiteNoRevision)
	case revision != account.Revision:
		return Website{}, hostaccounts.Account{}, huma.Error409Conflict(websiteStale)
	case account.State == "recovery_required":
		return Website{}, hostaccounts.Account{}, huma.Error503ServiceUnavailable(websiteRecovery, websiteRecoveryNote)
	case account.State != "active":
		return Website{}, hostaccounts.Account{}, huma.Error409Conflict(ownCertificateNotActive, websiteSuspendedNote)
	case account.Web.PHPVersion == "" || account.SiteFolderChanged:
		return Website{}, hostaccounts.Account{}, huma.Error409Conflict(ownCertificateNotLive)
	}
	return site, account, nil
}

// definiteRefusal: the broker answered, and changed nothing.
func definiteRefusal(err error) bool {
	return errors.Is(err, hostaccounts.ErrCertificateRejected) || errors.Is(err, hostaccounts.ErrInvalid) || errors.Is(err, hostaccounts.ErrWebRejected) || errors.Is(err, hostaccounts.ErrConflict) || errors.Is(err, hostaccounts.ErrNotFound)
}

// ownCertificateError names what the broker's refusal means for a
// certificate the panel already checked.
func ownCertificateError(err error) error {
	technical := errors.New("account service: " + err.Error())
	switch {
	case errors.Is(err, hostaccounts.ErrCertificateRejected):
		return huma.Error422UnprocessableEntity(ownCertificateNoMatch, technical)
	case errors.Is(err, hostaccounts.ErrInvalid):
		return huma.Error422UnprocessableEntity(ownCertificateForm, technical)
	}
	return websiteChangeError(err, ownCertificateRejected)
}

// settleOwn keeps only the record of the certificate installed now; a
// record it cannot write stays, and marks nothing it should not.
func settleOwn(o Options, id, installed string) {
	if err := o.OwnCertificates.Settle(id, installed); err != nil {
		log.Printf("own certificates: %s: the record could not be tidied: %v", id, err)
	}
}

// ownRecords reads the record of own certificates for a list or a page;
// one that cannot be read is logged and read as none, so the page still
// shows every website. ok is false then: a caller about to ask the
// certificate manager for a certificate asks nothing, since it cannot tell
// whether the website's certificate is its owner's.
func ownRecords(o Options) (all map[string][]owncert.Record, ok bool) {
	if o.OwnCertificates == nil {
		return nil, true
	}
	all, err := o.OwnCertificates.All()
	if err != nil {
		log.Printf("own certificates: %v", err)
		return nil, false
	}
	return all, true
}

// websiteHTTPS is the list entry's https for an account: whether it has a
// certificate, until when, and whether it is the one copied from the old
// server.
func websiteHTTPS(a hostaccounts.Account, certs SiteCertificates) WebsiteHTTPS {
	https := WebsiteHTTPS{On: a.Certificate != (hostaccounts.CertificateState{}), Temporary: a.TemporaryHTTPS}
	if a.Certificate.NotAfter > 0 {
		https.NotAfter = time.Unix(a.Certificate.NotAfter, 0).UTC().Format(time.RFC3339)
		// Copied only while the certificate in force is the copied one.
		if certs != nil {
			if until, ok := certs.CopiedUntil(a.ID); ok && until.Unix() == a.Certificate.NotAfter {
				https.Source = "copied"
			}
		}
	}
	return https
}

// addOwnCertificate marks the website's certificate as its own when one of
// its records names the certificate installed now. Its domains the
// certificate does not name are served over http only while it stays,
// which the aliases say (not_in_certificate), unless the owner asked to go
// back to a free certificate: the certificate manager then asks for one
// that names them.
func addOwnCertificate(site *Website, a hostaccounts.Account, records []owncert.Record) {
	r, ok := owncert.Find(records, a.Certificate.Fingerprint)
	if !ok || a.Certificate.NotAfter == 0 {
		return
	}
	names := certificateNames(a.Certificate)
	own := &WebsiteOwnCertificate{Names: names, Issuer: r.Issuer, Trusted: r.Trusted, InstalledAt: r.InstalledAt.UTC().Format(time.RFC3339), FreeAsked: !r.FreeAskedAt.IsZero(), NotNamed: []string{}}
	if own.Names == nil {
		own.Names = []string{a.Domain}
	}
	for _, d := range append([]string{a.Domain}, siteAliases(a)...) {
		if !slices.Contains(own.Names, d) {
			own.NotNamed = append(own.NotNamed, d)
		}
	}
	site.HTTPS.Source, site.HTTPS.Own = "own", own
	if own.FreeAsked {
		return
	}
	for i := range site.Aliases {
		if site.Aliases[i].HTTPS != "on" {
			site.Aliases[i].HTTPS = "not_in_certificate"
		}
	}
}

// certificateSiteOf is an account as the certificate manager sees it, as
// the panel's renewal list (certificateSite in cmd/sifruno) builds it.
func certificateSiteOf(a hostaccounts.Account) acme.Site {
	s := acme.Site{AccountID: a.ID, Domain: a.Domain, Aliases: slices.Clone(siteAliases(a)), Covered: certificateNames(a.Certificate), Revision: a.Revision, Active: a.State == "active"}
	s.Live = s.Active && a.Web.PHPVersion != "" && !a.SiteFolderChanged
	if a.Certificate.NotAfter > 0 {
		s.NotAfter = time.Unix(a.Certificate.NotAfter, 0)
	}
	return s
}

// ownSite marks a certificate manager's site as using its owner's own
// certificate, or as going back to a free one, from the panel's record.
func ownSite(s *acme.Site, fingerprint string, records []owncert.Record) {
	r, ok := owncert.Find(records, fingerprint)
	if !ok {
		return
	}
	s.Own, s.Replace = r.FreeAskedAt.IsZero(), !r.FreeAskedAt.IsZero()
}

// forgetOwnCertificate drops a deleted website's records. The delete
// already happened; a record left behind marks nothing, since no website
// has its id.
func forgetOwnCertificate(o Options, accountID string) {
	if o.OwnCertificates == nil {
		return
	}
	if err := o.OwnCertificates.Forget(accountID); err != nil {
		log.Printf("own certificates: website %s was deleted but its record could not be removed: %v", accountID, err)
	}
}
