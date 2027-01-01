package servers

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"sifruno/internal/netguard"
)

// The bounds on one question. Look with MaxSites websites is under 1 MiB.
const (
	Wait           = 5 * time.Second
	maxAnswerBytes = 2 << 20
)

// Client asks a server for its Look. The zero value is the panel's: the
// server's certificate is checked against this system's trusted
// authorities, no proxy is used, no redirect is followed and netguard's rule
// holds for every address. There is no setting that loosens any of these.
type Client struct {
	// For this package's tests and the API's only.
	TestRoots    *x509.CertPool
	TestLoopback bool
}

// ServerProblem is why a server's answer is not shown: what happened, why, and
// what to do next. It never holds the token or the server's own words.
type ServerProblem struct {
	Kind      string `json:"kind" enum:"timeout,unreachable,unknown_host,certificate,blocked,redirect,token,access,old,busy,answer"`
	What      string `json:"what"`
	Why       string `json:"why"`
	Next      string `json:"next"`
	Technical string `json:"technical"`
}

func problem(kind, technical string) *ServerProblem {
	p := ServerProblem{Kind: kind, Technical: technical}
	switch kind {
	case "timeout":
		p.What, p.Why, p.Next = "This server did not answer in time", "It is overloaded, switched off, or a firewall drops the connection.", "Check that the server runs and that its panel's port is open to this server."
	case "unreachable":
		p.What, p.Why, p.Next = "This server could not be reached", "Nothing answered at that address: the server or its panel is off, or the address or port is wrong.", "Open its panel in your browser. If that works, check that this server may reach that address and port."
	case "unknown_host":
		p.What, p.Why, p.Next = "This server's name was not found", "This server could not look the host name up in DNS.", "Check the spelling of the address, and that the name has a DNS record."
	case "certificate":
		p.What, p.Why, p.Next = "This server's certificate is not trusted", "It is self-signed, expired or made for another name, so the token was not sent.", "Give that panel a certificate from a public authority for this address (on that server: Settings, Panel address). The check cannot be turned off."
	case "blocked":
		p.What, p.Why, p.Next = "The panel does not connect to that address", "It leads to a loopback, link-local or cloud metadata address.", "Change the address to the other server's own."
	case "redirect":
		p.What, p.Why, p.Next = "This address sends visitors somewhere else", "The token is only ever sent to the address you saved, so the redirect was not followed.", "Change the address to the one your browser ends up at when you open that panel, and paste the token again."
	case "token":
		p.What, p.Why, p.Next = "This server refused the token", "It was revoked or has expired, or that server went back to an older Sifruno.", "Create a new Look only token on that server and save it here with Change."
	case "access":
		p.What, p.Why, p.Next = "The token has the wrong access", "Only a Look only token is accepted, so that a token with more access is not kept here.", "On that server, create a token with Look only access, save it here with Change, and revoke the old one."
	case "old":
		p.What, p.Why, p.Next = "This server cannot be looked at yet", "It runs an older Sifruno without Look only access, or the address is not a Sifruno panel.", "Update that server, create a Look only token there and save it here with Change."
	case "busy":
		p.What, p.Why, p.Next = "This server asked to wait", "It has had too many requests or refused tokens lately.", "Wait a few minutes, then reload this page."
	default:
		p.What, p.Why, p.Next = "This server's answer cannot be read", "What came back is not what a Sifruno panel answers.", "Check that the address is that server's panel. If it is, update both servers."
	}
	return &p
}

// Ask reads one server's Look. address and token are as the store saved them.
func (c *Client) Ask(ctx context.Context, address, token string) (*Look, *ServerProblem) {
	ctx, cancel := context.WithTimeout(ctx, Wait)
	defer cancel()
	transport := &http.Transport{
		Proxy:                  nil,
		DialContext:            (&net.Dialer{Timeout: Wait, Control: netguard.Control(c.TestLoopback)}).DialContext,
		TLSClientConfig:        &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: c.TestRoots},
		DisableKeepAlives:      true,
		ForceAttemptHTTP2:      true,
		MaxResponseHeaderBytes: 16 << 10,
	}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address+"/api/v1/look", nil)
	if err != nil {
		return nil, problem("answer", "the saved address does not make a request")
	}
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("Accept", "application/json")
	response, err := client.Do(request)
	if err != nil {
		return nil, connectionProblem(err)
	}
	defer response.Body.Close()
	status := "GET /api/v1/look answered " + strconv.Itoa(response.StatusCode)
	body, err := io.ReadAll(io.LimitReader(response.Body, maxAnswerBytes+1))
	switch {
	case response.StatusCode >= 300 && response.StatusCode < 400:
		return nil, problem("redirect", status)
	case response.StatusCode == http.StatusUnauthorized:
		return nil, problem("token", status)
	case response.StatusCode == http.StatusForbidden:
		// An older release refuses any token outside its areas this way.
		if code := problemCode(body); code == "token_scope" || code == "token_not_look" {
			return nil, problem("access", status+" "+code)
		}
		return nil, problem("old", status)
	case response.StatusCode == http.StatusNotFound:
		return nil, problem("old", status)
	case response.StatusCode == http.StatusTooManyRequests:
		return nil, problem("busy", status)
	case response.StatusCode == http.StatusMisdirectedRequest:
		return nil, problem("answer", status+": that panel does not answer for this host name")
	case response.StatusCode != http.StatusOK:
		return nil, problem("answer", status)
	case err != nil:
		return nil, connectionProblem(err)
	case len(body) > maxAnswerBytes:
		return nil, problem("answer", "the answer is larger than 2 MiB")
	}
	look, ok := checked(body)
	if !ok {
		return nil, problem("answer", status+" with something else than a reading")
	}
	return look, nil
}

// problemCode is the code of the panel's refusal (operator.WriteError).
func problemCode(body []byte) string {
	var p struct {
		Error string `json:"error"`
	}
	_ = json.Unmarshal(body, &p)
	return p.Error
}

// connectionProblem names a failed connection. The error's own text is not
// kept: it can hold what the other server sent.
func connectionProblem(err error) *ServerProblem {
	var unknownAuthority x509.UnknownAuthorityError
	var hostname x509.HostnameError
	var invalid x509.CertificateInvalidError
	var verification *tls.CertificateVerificationError
	var dns *net.DNSError
	var network net.Error
	switch {
	case errors.Is(err, netguard.ErrBlocked):
		return problem("blocked", "refused before connecting")
	case errors.As(err, &hostname):
		return problem("certificate", "the certificate is for another host name")
	case errors.As(err, &unknownAuthority):
		return problem("certificate", "the certificate is signed by an authority this server does not trust")
	case errors.As(err, &invalid):
		return problem("certificate", "the certificate is expired or not valid for this use")
	case errors.As(err, &verification):
		return problem("certificate", "the certificate failed the check")
	case errors.As(err, &dns) && !dns.IsTimeout:
		return problem("unknown_host", "DNS lookup failed")
	case errors.Is(err, context.DeadlineExceeded) || errors.As(err, &network) && network.Timeout():
		return problem("timeout", "no answer within 5 seconds")
	}
	var op *net.OpError
	if errors.As(err, &op) && op.Op == "dial" {
		return problem("unreachable", "the connection was not accepted")
	}
	return problem("answer", "the connection ended without a proper answer")
}

var (
	versionForm = regexp.MustCompile(`^[0-9A-Za-z][0-9A-Za-z.+_() -]{0,63}$`)
	domainForm  = regexp.MustCompile(`^[a-z0-9_]([a-z0-9_-]{0,61}[a-z0-9_])?(\.[a-z0-9_]([a-z0-9_-]{0,61}[a-z0-9_])?)+$`)
	states      = []string{"active", "suspended", "recovery_required", "partly_deleted"}
	reasons     = []string{Repair, FolderChanged, CertificateExpired, CertificateNotRenewed, NoCertificate, Disk, Backup}
	offers      = []string{OfferOn, OfferStopped, OfferOff, OfferUnknown}
)

// Other is the reason shown for one this release does not know.
const Other = "other"

// checked reads another server's words. It is untrusted: each value is
// checked and bounded, and what fails the check is dropped. An entry dropped
// from websites still counts in website_count, so the page can say so.
func checked(body []byte) (*Look, bool) {
	var in Look
	if json.Unmarshal(body, &in) != nil || in.Version == "" || in.Websites == nil {
		return nil, false
	}
	out := &Look{Name: in.Name, Version: in.Version, Update: in.Update, Disk: space(in.Disk), Memory: space(in.Memory), WebsitesKnown: in.WebsitesKnown, Websites: []LookSite{}}
	if len(out.Name) > 253 || !utf8.ValidString(out.Name) || strings.ContainsFunc(out.Name, func(r rune) bool { return !unicode.IsPrint(r) }) {
		out.Name = ""
	}
	if !versionForm.MatchString(out.Version) {
		out.Version = "unknown"
	}
	if out.Update != UpdateAvailable && out.Update != UpdateNone {
		out.Update = UpdateUnknown
	}
	if in.Offers != nil {
		out.Offers = &LookOffers{Websites: offer(in.Offers.Websites), Email: offer(in.Offers.Email), DNS: offer(in.Offers.DNS)}
	}
	seen := map[string]bool{}
	for _, site := range in.Websites {
		if len(out.Websites) == MaxSites {
			break
		}
		if !idForm.MatchString(site.ID) || seen[site.ID] || len(site.Domain) > 253 || !domainForm.MatchString(site.Domain) || !slices.Contains(states, site.State) {
			continue
		}
		seen[site.ID] = true
		attention := []string{}
		for _, reason := range site.Attention {
			if !slices.Contains(reasons, reason) {
				reason = Other
			}
			if !slices.Contains(attention, reason) {
				attention = append(attention, reason)
			}
		}
		out.Websites = append(out.Websites, LookSite{ID: site.ID, Domain: site.Domain, State: site.State, Attention: attention})
	}
	out.WebsiteCount = max(len(out.Websites), min(in.WebsiteCount, 1_000_000))
	return out, true
}

// offer is a part's state; a word this release does not know is unknown.
func offer(word string) string {
	if slices.Contains(offers, word) {
		return word
	}
	return OfferUnknown
}

func space(in *LookSpace) *LookSpace {
	if in == nil || in.TotalBytes == 0 || in.UsedBytes > in.TotalBytes || in.TotalBytes > 1<<62 {
		return nil
	}
	return &LookSpace{UsedBytes: in.UsedBytes, TotalBytes: in.TotalBytes}
}
