package api

import (
	"context"

	"github.com/danielgtaylor/huma/v2"
	"sifruno/internal/hostaccounts"
)

// DNSSEC on a website's DNS zone, for an admin. The server makes the key and
// signs the zone's answers by itself; the DS record that names the key goes
// to the domain's registrar by hand. Until it is there nobody checks the
// signatures, so signing alone changes nothing for a visitor.

// WebsiteDNSSignBody signs the zone with DNSSEC.
type WebsiteDNSSignBody struct {
	ExpectedRevision uint64 `json:"expected_revision"`
	ExpectedSerial   uint32 `json:"expected_serial" doc:"The zone serial the page showed."`
}

type websiteDNSSignInput struct {
	AccountID string `path:"account_id"`
	Body      WebsiteDNSSignBody
}

const dnsSignNotLive = "This website is suspended or not set up yet, so its DNS zone cannot be signed. Resume it first, then try again."

// dnsSigning is what the routes share with the zone's others.
type dnsSigning struct {
	zoneSite func(context.Context, string, uint64, bool) (hostaccounts.Account, hostaccounts.DNSService, error)
	answer   func(context.Context, hostaccounts.Account, hostaccounts.DNSZone) *websiteDNSOutput
	mutation func(id, path, summary, description string) huma.Operation
}

func registerDNSSigning(a huma.API, d dnsSigning) {
	huma.Register(a, d.mutation("sign-website-dns", "/sign", "Sign a website's DNS zone with DNSSEC",
		"This server makes a key and signs the zone's answers with it; the answer's keys hold the DS record for the domain's registrar. Nothing changes for visitors until the registrar has it. A zone that is signed already is answered as it is. The key is kept on this server only, and no backup holds it. The zone's serial must still be expected_serial. 409 when the website is not live."),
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
				return nil, websiteDNSError(err, "", dnsRefused)
			}
			return d.answer(ctx, account, z), nil
		})
}
