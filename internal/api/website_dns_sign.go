package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/danielgtaylor/huma/v2"
	"sifruno/internal/hostaccounts"
)

// DNSSEC on a website's DNS zone, for an admin. The server makes the key and
// signs the zone's answers by itself; the DS record that names the key goes
// to the domain's registrar by hand. Until it is there nobody checks the
// signatures, so signing alone changes nothing for a visitor.
//
// Stopping is the dangerous half. PowerDNS deletes the key with the
// signatures, and while the registrar, or a resolver that remembers its
// answer, still has the DS record, everyone who checks DNSSEC refuses the
// domain's answers. So the panel looks the DS record up before it stops, and
// before it removes a signed zone. It is the panel's advice: the broker only
// carries out what an admin asked for.

// WebsiteDNSSignBody signs the zone with DNSSEC.
type WebsiteDNSSignBody struct {
	ExpectedRevision uint64 `json:"expected_revision"`
	ExpectedSerial   uint32 `json:"expected_serial" doc:"The zone serial the page showed."`
}

// WebsiteDNSUnsignBody stops signing the zone.
type WebsiteDNSUnsignBody struct {
	ExpectedRevision uint64 `json:"expected_revision"`
	ExpectedSerial   uint32 `json:"expected_serial" doc:"The zone serial the page showed."`
	ConfirmDomain    string `json:"confirm_domain,omitempty" maxLength:"253" doc:"The website's domain, typed by the person to accept that it may stop working. Needed only after a refusal whose errors name body.confirm_domain: the registrar has a DS record, or the server could not tell."`
}

type websiteDNSSignInput struct {
	AccountID string `path:"account_id"`
	Body      WebsiteDNSSignBody
}

type websiteDNSUnsignInput struct {
	AccountID string `path:"account_id"`
	Body      WebsiteDNSUnsignBody
}

const (
	dnsSignNotLive = "This website is suspended or not set up yet, so its DNS zone cannot be signed. Resume it first, then try again."

	dnsStopNoAnswer = "The DNS server did not answer, so nothing was changed. Try again in a minute. If it keeps failing, check the DNS service on this server."
	dnsStopTooSoon  = "The panel looks up the domain's DS record before it does this, and it did so for this domain a moment ago, so nothing was changed. Wait a few seconds, then try again."
	dnsStopBusy     = "The panel looks up the domain's DS record before it does this, and it is looking up other domains just now, so nothing was changed. Wait a few seconds, then try again."
	// dnsLookIsNoProof is for the descriptions of the routes that look first:
	// the panel cannot empty its resolver's cache, and a registry's "no DS
	// record" is kept there for up to a day.
	dnsLookIsNoProof = "That look cannot prove that there is no DS record: it is what this server's resolver knows, and one entered within the last day may not be seen yet."
	dnsStopWhere     = "Remove the DS record at the domain's registrar first, often under DNSSEC."
)

// dnsSigning is what the routes share with the zone's others.
type dnsSigning struct {
	zoneSite func(context.Context, string, uint64, bool) (hostaccounts.Account, hostaccounts.DNSService, error)
	answer   func(context.Context, hostaccounts.Account, hostaccounts.DNSZone) *websiteDNSOutput
	mutation func(id, path, summary, description string) huma.Operation
	stopping dnsStopping
}

func registerDNSSigning(a huma.API, d dnsSigning) {
	huma.Register(a, d.mutation("sign-website-dns", "/sign", "Sign a website's DNS zone with DNSSEC",
		"This server makes a key and signs the zone's answers with it; the answer's keys hold the DS record for the domain's registrar. Nothing changes for visitors until the registrar has it. It belongs there two days after the last of these two: the domain's name servers were changed to this server's, and the zone was signed. Until then some resolvers remember the answers from before, which carry no signature by this key, and refuse the domain. A zone that is signed already is answered as it is. The key is kept on this server only, and no backup holds it. The zone's serial must still be expected_serial. 409 when the website is not live."),
		func(ctx context.Context, in *websiteDNSSignInput) (*websiteDNSOutput, error) {
			account, service, err := d.zoneSite(ctx, in.AccountID, in.Body.ExpectedRevision, true)
			if err != nil {
				return nil, err
			}
			if in.Body.ExpectedSerial == 0 {
				return nil, huma.Error422UnprocessableEntity(dnsNoSerial)
			}
			if account.State != "active" {
				return nil, huma.Error409Conflict(dnsSignNotLive, websiteSuspendedNote)
			}
			z, err := service.SignDNS(ctx, account.ID, hostaccounts.SignDNSInput{ExpectedRevision: account.Revision, ExpectedSerial: in.Body.ExpectedSerial}, siteActor(ctx))
			if err != nil {
				return nil, dnsNewChangeError(ctx, service, account.ID, err, "", dnsRefused)
			}
			return d.answer(ctx, account, z), nil
		})
	huma.Register(a, d.mutation("unsign-website-dns", "/unsign", "Stop signing a website's DNS zone",
		"Deletes the zone's keys, so its answers carry no signatures any more; its records stay. The server first looks up the domain's DS record. 409 with an error at body.confirm_domain when the registrar has one, or when the server could not tell: nothing is changed, and the same request with confirm_domain goes ahead without a look. "+dnsLookIsNoProof+" Resolvers that asked before can keep a removed DS record for its time to live. Signing again makes another key. The zone's serial must still be expected_serial. 429 with Retry-After within a few seconds of the last such look for the domain."),
		func(ctx context.Context, in *websiteDNSUnsignInput) (*websiteDNSOutput, error) {
			account, service, err := d.zoneSite(ctx, in.AccountID, in.Body.ExpectedRevision, true)
			if err != nil {
				return nil, err
			}
			if in.Body.ExpectedSerial == 0 {
				return nil, huma.Error422UnprocessableEntity(dnsNoSerial)
			}
			if err := d.stopping.allow(ctx, service, account, in.Body.ExpectedSerial, in.Body.ConfirmDomain); err != nil {
				return nil, err
			}
			z, err := service.UnsignDNS(ctx, account.ID, hostaccounts.UnsignDNSInput{ExpectedRevision: account.Revision, ExpectedSerial: in.Body.ExpectedSerial}, siteActor(ctx))
			if err != nil {
				return nil, dnsNewChangeError(ctx, service, account.ID, err, "", dnsRefused)
			}
			return d.answer(ctx, account, z), nil
		})
}

// dnsStopping looks a signed zone's DS record up before the zone loses its
// keys. Its limits are the DNS check's, counted apart: the check is open to
// customers, and one who keeps checking must not keep an admin from
// stopping. Only an admin reaches these (customer_routes.go).
type dnsStopping struct {
	limits *dnsCheckLimiter
	lookup DNSLookup
}

// allow says whether a zone may lose its keys now: it is not signed, or the
// domain has no DS record, or the person typed the domain to accept what
// happens. A zone that is not at the serial the page showed is left to the
// broker, which refuses it.
func (d dnsStopping) allow(ctx context.Context, service hostaccounts.DNSService, account hostaccounts.Account, serial uint32, typed string) error {
	const field = "body.confirm_domain"
	if typed != "" {
		if typed != account.Domain {
			return huma.Error422UnprocessableEntity("Type the website's domain, "+account.Domain+", exactly to confirm. Nothing was changed.", &huma.ErrorDetail{Location: field, Message: "confirm_domain is not the website's domain"})
		}
		return nil
	}
	z, err := service.DNSZone(ctx, account.ID)
	switch {
	case errors.Is(err, hostaccounts.ErrUnavailable):
		return huma.Error503ServiceUnavailable(dnsStopNoAnswer, dnsNote(err, dnsNoAnswerStep))
	case err != nil:
		return websiteDNSError(err, "", dnsRefused)
	case !z.Signed || z.Serial != serial:
		return nil
	}
	wait, why, ok := d.limits.start(account.ID, dnsCheckNow())
	if !ok {
		words := dnsStopTooSoon
		if why == dnsCheckServerBusy {
			words = dnsStopBusy
		}
		return huma.ErrorWithHeaders(huma.Error429TooManyRequests(words), http.Header{"Retry-After": {retryAfter(wait)}})
	}
	defer func() { d.limits.done(account.ID, dnsCheckNow()) }()
	lookCtx, cancel := context.WithTimeout(ctx, dnsCheckLimit)
	defer cancel()
	ds := checkDS(lookCtx, d.lookup, account.Domain, zoneDNSKeys(z), mayNameOthers(ctx))
	if ds.State == dnsDSNone {
		return nil
	}
	return huma.Error409Conflict(dnsStopWords(ds), &huma.ErrorDetail{Location: field, Message: dsTechnical(ds)})
}

// dnsStopWords says why a signed zone should not lose its keys now, and what
// to do first.
func dnsStopWords(ds *WebsiteDNSDS) string {
	kept := dsKept(ds.TTL)
	switch ds.State {
	case dnsDSFits:
		return "The domain's registrar has the DS record of this zone's key, so nothing was changed. While it is there, many internet providers accept only answers signed with that key, and the domain would stop working for their visitors. " + dnsStopWhere + " Then wait " + kept + ", as others can keep it that long, and try again."
	case dnsDSDoesNotFit:
		return "The domain's registrar has a DS record, but not one of this zone's keys, so nothing was changed. The name servers that the domain uses now decide what to do: \"Check the name servers\" shows them. If they are this server's, the domain already fails for many visitors. " + dnsStopWhere + " Then wait " + kept + ", as others can keep it that long, and try again. If they are another DNS host's, this zone does not answer for the domain: type the domain to go on, and ask that host whether the DS record is its own."
	}
	return "The panel could not find out whether the domain's registrar has a DS record, so nothing was changed. If it has this zone's, the domain would stop working for many visitors. Look at the registrar, often under DNSSEC. If a DS record is there, remove it and wait two days, as others can keep it that long, then try again."
}

// dsKept is how long resolvers may keep a DS record after it is gone, in
// words: the registry's own time to live, or two days when the answer did not
// say, twice what .com sets. The panel says the same (web/src/lib/dnssec.ts).
func dsKept(ttl uint32) string {
	n, one := (uint64(ttl)+3599)/3600, "hour"
	switch {
	case ttl == 0:
		return "two days"
	case ttl <= 3540:
		n, one = (uint64(ttl)+59)/60, "minute"
	}
	if n == 1 {
		return "1 " + one
	}
	return strconv.FormatUint(n, 10) + " " + one + "s"
}

// dsTechnical is the look's answer for Technical details.
func dsTechnical(ds *WebsiteDNSDS) string {
	if ds.State == dnsNotChecked {
		return ds.Technical
	}
	found := make([]string, len(ds.Found))
	for i, r := range ds.Found {
		found[i] = fmt.Sprintf("%d %d %d %s", r.KeyTag, r.Algorithm, r.DigestType, r.Digest)
	}
	return "DS records at the registrar: " + strings.Join(found, ", ")
}
