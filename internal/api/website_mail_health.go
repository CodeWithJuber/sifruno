package api

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/miekg/dns"
	"sifruno/internal/hostaccounts"
)

// Mail health on a website's Email page: whether mail from the domain should
// reach inboxes, as the rest of the internet sees the domain now. Since
// February 2024 Google and Yahoo want SPF or DKIM from every sender, DMARC
// from many, and a reverse name of the sending address that leads back to
// it; mail without them goes to spam or is refused. The Email page's records
// say how the zone on this server stands; this says what DNS gives for the
// domain wherever its zone is, and for this server's address.
//
// It is built like "Check now" (dns_check.go): it only reads, it looks up
// only the website's own names and what their records name, never a name from
// the request, within dnsCheckLimit, and a website has one check at a time
// and dnsCheckInterval between them (429 with Retry-After), counted for this
// route by itself. The domain's own records are asked of one of its name
// servers directly (LookupAt), so that a change shows at once and not after
// a resolver's copy runs out; when that gives no answer, this server's
// resolver is asked, and the answer says that it may be old. What this
// server's IPv4 address is called is asked of this server's resolver, never
// of /etc/hosts. IPv4 only: this server sends and serves over IPv4.

// The checks, in the order the page shows them.
const (
	mailCheckMX    = "mx"
	mailCheckSPF   = "spf"
	mailCheckDKIM  = "dkim"
	mailCheckDMARC = "dmarc"
	mailCheckPTR   = "ptr"
)

// The state of a check.
const (
	mailOK         = "ok"
	mailFix        = "fix"
	mailNotChecked = "not_checked"
)

// Where an answer came from.
const (
	mailFromNameServer = "name_server"
	mailFromResolver   = "resolver"
)

// What the page says first.
const (
	mailVerdictOK      = "ok"
	mailVerdictSpam    = "spam"
	mailVerdictRefused = "refused"
	mailVerdictUnknown = "unknown"
)

// mailFoundMost is the most values a check lists, and mailTextMost the
// longest one, in bytes (a TXT record holds about 4,000 at most in a zone
// here).
const (
	mailFoundMost = 16
	mailTextMost  = 4096
)

// WebsiteMailHealth is what Mail health found.
type WebsiteMailHealth struct {
	CheckedAt string `json:"checked_at" doc:"When this server finished looking, RFC 3339 in UTC."`
	Domain    string `json:"domain"`
	MailHost  string `json:"mail_host" doc:"This server's mail host, which the MX and SPF records must name and the reverse name should be."`
	Address   string `json:"address,omitempty" doc:"This server's public IPv4 address, which sends the domain's mail. Absent when the panel does not know it."`
	Verdict   string `json:"verdict" enum:"ok,spam,refused,unknown" doc:"ok: every check is ok. spam: something needs fixing, and big providers may put the domain's mail in spam. refused: the reverse name is wrong, or neither SPF nor DKIM is right, and big providers refuse the mail. unknown: nothing needs fixing that could be checked, but a check could not be done."`
	ToFix     int    `json:"to_fix" doc:"How many checks need fixing."`
	Zone      string `json:"zone" enum:"hosted,elsewhere,unread" doc:"Where the domain's DNS zone is, as the Email page's dns.state says: hosted here, where the DNS action writes the records; elsewhere, where the records are added at the company that runs the domain's DNS; or unread."`
	// One name server is asked; which one is public.
	NameServer string             `json:"name_server,omitempty" doc:"The domain's name server that was asked for its records. Absent when none could be asked."`
	Fallback   string             `json:"fallback,omitempty" doc:"Why some of the domain's records were asked of this server's resolver instead, which may give an answer from before a change, for Technical details."`
	Checks     []WebsiteMailCheck `json:"checks" doc:"mx, spf, dkim, dmarc and ptr, in that order."`
}

// WebsiteMailCheck is one check.
type WebsiteMailCheck struct {
	Check   string `json:"check" enum:"mx,spf,dkim,dmarc,ptr"`
	State   string `json:"state" enum:"ok,fix,not_checked"`
	Problem string `json:"problem,omitempty" enum:"missing,elsewhere,partly,no_mail,several,not_allowed,too_many_lookups,broken,different,pending,not_back,no_address,timeout,failed" doc:"With fix: mx missing, elsewhere (no MX record names mail_host), partly (others too) or no_mail (it says the domain takes no mail); spf missing, several, not_allowed (it does not let this server send), too_many_lookups (more than 10) or broken; dkim missing or different (another key); dmarc missing, several or broken (no valid p=); ptr missing or not_back (the name does not lead back to address). With not_checked: timeout or failed, as for Check now; dkim pending (the mail server has not made its key yet); spf and ptr no_address (this server's IPv4 address is not known)."`
	Note    string `json:"note,omitempty" enum:"policy_none,needs_mx,other_name" doc:"With ok: dmarc policy_none (p=none: providers only report fakes); ptr other_name (the reverse name is not mail_host). With spf not_allowed: needs_mx (the SPF record allows the domain's mail servers, and MX does not name this server)."`
	Name    string `json:"name" doc:"The name looked up: the domain, a DKIM key's name, _dmarc.<domain>, or the reverse name of address."`
	Source  string `json:"source,omitempty" enum:"name_server,resolver" doc:"name_server: the domain's own name server answered. resolver: this server's resolver did, and may have kept an answer from before a change."`
	// What DNS gave, as it gave it, for Technical details.
	Found []string `json:"found" doc:"The values DNS gave for the check, at most 16, each at most 4,096 bytes: MX as 'preference host', TXT records whole, PTR names."`
	// What to add at the company that runs the domain's DNS, or for ptr at
	// the company that runs this server's address.
	Records   []WebsiteMailRecord `json:"records,omitempty" doc:"With fix: the records that make it right. For mx, spf, dkim and dmarc, what the domain's zone needs (spf merged into the one there); for ptr, the PTR record of address, which only the company that runs this server's address can set. Absent where no record alone puts it right (several, too_many_lookups, broken)."`
	Technical string              `json:"technical,omitempty" doc:"With not_checked, and for broken: what went wrong, in the resolver's own words."`
}

// WebsiteMailRecord is one record to add.
type WebsiteMailRecord struct {
	Name  string `json:"name" doc:"Relative to the domain, @ for the domain itself; for PTR, the whole reverse name."`
	Type  string `json:"type" enum:"MX,TXT,PTR"`
	Value string `json:"value"`
}

const (
	mailHealthNotHosted = "Email is not on for this website, so there is no mail to check. Reload the page to see it as it is now."
	mailHealthOff       = "This server does not host email, so there is no mail to check. Whoever runs this server can turn that on."
	mailHealthTooSoon   = "This website's mail was checked a moment ago. Wait a few seconds, then check again."
	mailHealthStillOn   = "A check of this website's mail is still running. Wait for its answer, then check again if you need to."
	mailHealthBusy      = "The server is checking the mail of other websites just now. Wait a few seconds, then check again."
)

// registerWebsiteMailHealth takes emailSite, which finds a website, and
// zone, which reads where its DNS is (website_email.go).
func registerWebsiteMailHealth(a huma.API, o Options,
	emailSite func(ctx context.Context, id string, revision uint64, change bool) (hostaccounts.Account, emailService, error),
	zone func(ctx context.Context, id string) (WebsiteEmailDNS, []hostaccounts.DNSRecordSet)) {
	limits, lookup := newDNSCheckLimiter(), dnsLookup
	type output struct{ Body WebsiteMailHealth }
	huma.Register(a, huma.Operation{OperationID: "check-website-mail-health", Method: http.MethodGet, Path: emailRoute + "/health", SkipValidateParams: true,
		Summary:     "Whether mail from a website's domain should reach inboxes",
		Description: "Looks up the domain's MX, SPF, DKIM and DMARC records, asking one of its own name servers, and the reverse name of this server's IPv4 address, within a few seconds, and compares them with what this server's mail needs. Changes nothing. 409 when email is not on for the website; 429 with Retry-After when the last check is still on or ended a moment ago.",
	}, func(ctx context.Context, in *websiteInput) (*output, error) {
		account, service, err := emailSite(ctx, in.AccountID, 0, false)
		if err != nil {
			return nil, err
		}
		email, err := service.Email(ctx, account.ID)
		switch {
		case errors.Is(err, hostaccounts.ErrEmailOff):
			return nil, huma.Error409Conflict(mailHealthOff, errors.New(err.Error()+"; "+emailOffStep))
		case errors.Is(err, hostaccounts.ErrUnavailable):
			return nil, huma.Error503ServiceUnavailable(emailNoAnswer, errors.New(err.Error()+"; "+emailNoAnswerStep))
		case err != nil:
			return nil, websiteEmailError(err, "", emailRefused)
		case !email.Available:
			return nil, huma.Error409Conflict(mailHealthOff, errors.New(emailOffStep))
		case !email.Hosted || email.MailHost == "":
			return nil, huma.Error409Conflict(mailHealthNotHosted)
		}
		wait, why, ok := limits.start(account.ID, dnsCheckNow())
		if !ok {
			switch why {
			case dnsCheckStillOn:
				why = mailHealthStillOn
			case dnsCheckServerBusy:
				why = mailHealthBusy
			default:
				why = mailHealthTooSoon
			}
			return nil, huma.ErrorWithHeaders(huma.Error429TooManyRequests(why), http.Header{"Retry-After": {retryAfter(wait)}})
		}
		defer func() { limits.done(account.ID, dnsCheckNow()) }()
		where, _ := zone(ctx, account.ID)
		checkCtx, cancel := context.WithTimeout(ctx, dnsCheckLimit)
		defer cancel()
		body := checkMailHealth(checkCtx, lookup, mailHealthIn{
			domain: strings.ToLower(account.Domain), mailHost: mxHost(email.MailHost), records: email.Records,
			ours: mailAddress(o.ServerAddress), admin: mayNameOthers(ctx),
		})
		body.Zone, body.CheckedAt = where.State, dnsCheckNow().UTC().Format(time.RFC3339)
		return &output{body}, nil
	})
}

// mailAddress is this server's public IPv4 address, or an invalid one.
func mailAddress(address string) netip.Addr {
	if to := websitePointTo(address); to != nil && to.Type == "A" {
		return netip.MustParseAddr(to.Address)
	}
	return netip.Addr{}
}

type mailHealthIn struct {
	domain, mailHost string
	records          []hostaccounts.DNSRecordSet
	ours             netip.Addr
	admin            bool
}

// checkMailHealth runs the checks, all at once after the name server is
// found, and says what they mean together.
func checkMailHealth(ctx context.Context, lookup DNSLookup, in mailHealthIn) WebsiteMailHealth {
	out := WebsiteMailHealth{Domain: in.domain, MailHost: in.mailHost}
	if in.ours.IsValid() {
		out.Address = in.ours.String()
	}
	var ptr WebsiteMailCheck
	var wg sync.WaitGroup
	wg.Go(func() { ptr = checkPTR(ctx, lookup, in) })
	ask := &mailAsk{lookup: lookup, domain: in.domain, admin: in.admin}
	ask.server, out.NameServer, ask.fell = findNameServer(ctx, lookup, in.domain, in.admin)
	checks := make([]WebsiteMailCheck, 4)
	wg.Go(func() { checks[0] = checkMX(ctx, ask, in) })
	wg.Go(func() { checks[1] = checkSPF(ctx, ask, in) })
	wg.Go(func() { checks[2] = checkDKIM(ctx, ask, in) })
	wg.Go(func() { checks[3] = checkDMARC(ctx, ask, in) })
	wg.Wait()
	out.Checks = append(checks, ptr)
	if fell := ask.fallback(); fell != "" && slices.ContainsFunc(checks, func(c WebsiteMailCheck) bool { return c.Source == mailFromResolver }) {
		out.Fallback = fell
	}
	out.Verdict, out.ToFix = mailVerdict(out.Checks)
	return out
}

// mailVerdict says what the checks mean together. Big providers refuse mail
// from an address without a reverse name that leads back to it, and mail
// that neither SPF nor DKIM vouches for.
func mailVerdict(checks []WebsiteMailCheck) (string, int) {
	state := map[string]string{}
	fix, unknown := 0, false
	for _, c := range checks {
		state[c.Check] = c.State
		switch c.State {
		case mailFix:
			fix++
		case mailNotChecked:
			unknown = true
		}
	}
	switch {
	case state[mailCheckPTR] == mailFix || state[mailCheckSPF] == mailFix && state[mailCheckDKIM] == mailFix:
		return mailVerdictRefused, fix
	case fix > 0:
		return mailVerdictSpam, fix
	case unknown:
		return mailVerdictUnknown, 0
	}
	return mailVerdictOK, 0
}

// ---- Asking for the domain's own records -----------------------------------

// mailAsk asks for the domain's own records: of server, one of its name
// servers, when there is one, else of this server's resolver, which is also
// asked when server gives no answer. Names outside the domain (a record that
// an SPF record includes) go to the resolver.
type mailAsk struct {
	lookup DNSLookup
	domain string
	server netip.Addr
	admin  bool
	mu     sync.Mutex
	fell   []string
}

// findNameServer finds one of the domain's name servers with a public IPv4
// address, within askTry: its address, its name, and when there is none,
// why, for Technical details. A name server is never one of this server's
// private or loopback addresses: the domain's records choose it.
func findNameServer(ctx context.Context, lookup DNSLookup, domain string, admin bool) (netip.Addr, string, []string) {
	ctx, cancel := context.WithTimeout(ctx, askTry)
	defer cancel()
	records, err := lookup.LookupNS(ctx, domain+".")
	var names []string
	for _, r := range records {
		names = append(names, r.Host)
	}
	names = dnsNameServerNames(names)
	if len(names) == 0 {
		if dnsProblem(err) != "" {
			return netip.Addr{}, "", []string{"NS record: " + dnsErrorText(err, admin)}
		}
		return netip.Addr{}, "", []string{"NS record: " + domain + " has none"}
	}
	var why []string
	for _, name := range names[:min(len(names), 2)] {
		found, err := lookup.LookupAt(ctx, netip.Addr{}, name+".", dns.TypeA)
		if dnsProblem(err) != "" {
			why = append(why, "A record of the name server: "+dnsErrorText(err, admin))
			continue
		}
		for _, rr := range found {
			if a, ok := rr.(*dns.A); ok {
				if addr := mailAddress(a.A.String()); addr.IsValid() {
					return addr, name, nil
				}
			}
		}
		why = append(why, "A record of the name server: "+name+" has no public IPv4 address")
	}
	return netip.Addr{}, "", why
}

// own says whether a name is the domain's or under it.
func (m *mailAsk) own(name string) bool {
	name = strings.ToLower(strings.TrimSuffix(name, "."))
	return name == m.domain || strings.HasSuffix(name, "."+m.domain)
}

func (m *mailAsk) fall(why string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !slices.Contains(m.fell, why) {
		m.fell = append(m.fell, why)
	}
}

func (m *mailAsk) fallback() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return strings.Join(m.fell, "; ")
}

// direct asks the name server for name's records of one type, and says
// whether its answer counts. A name that leads elsewhere by CNAME does not:
// the resolver follows it.
func (m *mailAsk) direct(ctx context.Context, name string, qtype uint16) ([]dns.RR, bool, error) {
	if !m.server.IsValid() || !m.own(name) {
		return nil, false, nil
	}
	found, err := m.lookup.LookupAt(ctx, m.server, name+".", qtype)
	if dnsProblem(err) != "" {
		m.fall(dns.TypeToString[qtype] + " record: " + dnsErrorText(err, m.admin))
		return nil, false, nil
	}
	var own []dns.RR
	cname := false
	for _, rr := range found {
		switch {
		case !strings.EqualFold(rr.Header().Name, dns.Fqdn(name)):
		case rr.Header().Rrtype == qtype:
			own = append(own, rr)
		case rr.Header().Rrtype == dns.TypeCNAME:
			cname = true
		}
	}
	if cname && len(own) == 0 {
		m.fall(dns.TypeToString[qtype] + " record: " + name + " is a CNAME record")
		return nil, false, nil
	}
	return own, true, err
}

// txt gives name's TXT records, each one's strings joined, and where they
// came from.
func (m *mailAsk) txt(ctx context.Context, name string) ([]string, string, error) {
	if found, ok, err := m.direct(ctx, name, dns.TypeTXT); ok {
		var out []string
		for _, rr := range found {
			out = append(out, strings.Join(rr.(*dns.TXT).Txt, ""))
		}
		return out, mailFromNameServer, err
	}
	out, err := m.lookup.LookupTXT(ctx, name+".")
	return out, mailFromResolver, err
}

// mx gives name's MX records and where they came from.
func (m *mailAsk) mx(ctx context.Context, name string) ([]*net.MX, string, error) {
	if found, ok, err := m.direct(ctx, name, dns.TypeMX); ok {
		var out []*net.MX
		for _, rr := range found {
			r := rr.(*dns.MX)
			out = append(out, &net.MX{Host: r.Mx, Pref: r.Preference})
		}
		return out, mailFromNameServer, err
	}
	out, err := m.lookup.LookupMX(ctx, name+".")
	return out, mailFromResolver, err
}

// ipv4 gives name's IPv4 addresses, never from /etc/hosts.
func (m *mailAsk) ipv4(ctx context.Context, name string) ([]netip.Addr, error) {
	found, ok, err := m.direct(ctx, name, dns.TypeA)
	if !ok {
		found, err = m.lookup.LookupAt(ctx, netip.Addr{}, name+".", dns.TypeA)
	}
	return ipv4s(found), err
}

func ipv4s(records []dns.RR) []netip.Addr {
	var out []netip.Addr
	for _, rr := range records {
		if a, ok := rr.(*dns.A); ok {
			if addr, ok := netip.AddrFromSlice(a.A.To4()); ok {
				out = append(out, addr)
			}
		}
	}
	return out
}

// ---- The checks ------------------------------------------------------------

// notChecked is a check without an answer.
func notChecked(c WebsiteMailCheck, err error, what string, admin bool) WebsiteMailCheck {
	c.State, c.Problem = mailNotChecked, dnsProblem(err)
	if c.Problem == "" {
		c.Problem = dnsFailed
	}
	c.Technical = what + ": " + dnsErrorText(err, admin)
	return c
}

// found bounds what DNS gave for the answer.
func found(values []string) []string {
	out := make([]string, 0, min(len(values), mailFoundMost))
	for _, v := range values[:min(len(values), mailFoundMost)] {
		if len(v) > mailTextMost {
			v = strings.ToValidUTF8(v[:mailTextMost], "")
		}
		out = append(out, v)
	}
	return out
}

// wanted are the records of the website's email that a check is about.
func wanted(records []hostaccounts.DNSRecordSet, keep func(hostaccounts.DNSRecordSet) bool) []WebsiteMailRecord {
	var out []WebsiteMailRecord
	for _, r := range records {
		if len(r.Values) > 0 && keep(r) {
			out = append(out, WebsiteMailRecord{Name: r.Name, Type: r.Type, Value: r.Values[0]})
		}
	}
	return out
}

func isDKIMName(name string) bool { return strings.HasSuffix(name, "._domainkey") }

func ourSPF(records []hostaccounts.DNSRecordSet) []WebsiteMailRecord {
	return wanted(records, func(r hostaccounts.DNSRecordSet) bool {
		_, spf := spfTerms(r.Values[0])
		return r.Name == "@" && r.Type == "TXT" && spf
	})
}

// checkMX: the domain's mail comes to this server when every MX record names
// its mail host.
func checkMX(ctx context.Context, ask *mailAsk, in mailHealthIn) WebsiteMailCheck {
	c := WebsiteMailCheck{Check: mailCheckMX, Name: in.domain, Found: []string{}}
	records, source, err := ask.mx(ctx, in.domain)
	c.Source = source
	if dnsProblem(err) != "" {
		return notChecked(c, err, "MX record", in.admin)
	}
	mx := mxRecords(records, in.mailHost)
	var values []string
	for _, r := range mx {
		values = append(values, strconv.Itoa(int(r.Preference))+" "+r.Host)
	}
	c.Found = found(values)
	problem := map[string]string{dnsNoRecord: "missing", mailElsewhere: "elsewhere", dnsPartlyHere: "partly", mailRefused: "no_mail"}[mailArrivalState(mx)]
	if problem == "" {
		c.State = mailOK
		return c
	}
	c.State, c.Problem = mailFix, problem
	c.Records = wanted(in.records, func(r hostaccounts.DNSRecordSet) bool { return r.Type == "MX" })
	return c
}

// checkSPF: the domain's one SPF record lets this server send.
func checkSPF(ctx context.Context, ask *mailAsk, in mailHealthIn) WebsiteMailCheck {
	c := WebsiteMailCheck{Check: mailCheckSPF, Name: in.domain, Found: []string{}}
	texts, source, err := ask.txt(ctx, in.domain)
	c.Source = source
	if dnsProblem(err) != "" {
		return notChecked(c, err, "TXT record", in.admin)
	}
	records := spfRecords(texts)
	c.Found = found(records)
	ours := ourSPF(in.records)
	switch {
	case len(records) == 0:
		c.State, c.Problem, c.Records = mailFix, "missing", ours
		return c
	case len(records) > 1:
		c.State, c.Problem = mailFix, "several"
		return c
	}
	s := &spfCheck{ctx: ctx, ask: ask, ours: in.ours, mailHost: in.mailHost}
	switch s.evaluate(in.domain, records[0], 0) {
	case spfPass:
		c.State = mailOK
	case spfBroken:
		c.State, c.Problem, c.Technical = mailFix, s.why, s.detail
	case spfNoAnswer:
		if errors.Is(s.err, errSPFTooDeep) {
			c.State, c.Problem, c.Technical = mailNotChecked, dnsFailed, s.err.Error()
			return c
		}
		return notChecked(c, s.err, "While following the SPF record", in.admin)
	default:
		if !in.ours.IsValid() {
			c.State, c.Problem = mailNotChecked, "no_address"
			return c
		}
		c.State, c.Problem = mailFix, "not_allowed"
		if len(ours) == 1 {
			merged, same := spfMerge(records[0], ours[0].Value)
			if same {
				c.Note = "needs_mx"
			} else {
				c.Records = []WebsiteMailRecord{{Name: "@", Type: "TXT", Value: merged}}
			}
		}
	}
	return c
}

// dkimKey is a DKIM record's public key (its p= tag), without spaces.
func dkimKey(value string) string {
	for tag := range strings.SplitSeq(value, ";") {
		name, key, ok := strings.Cut(strings.TrimSpace(tag), "=")
		if ok && strings.TrimSpace(name) == "p" {
			return strings.Join(strings.Fields(key), "")
		}
	}
	return ""
}

// checkDKIM: each key the mail server signs with is in DNS as it has it.
func checkDKIM(ctx context.Context, ask *mailAsk, in mailHealthIn) WebsiteMailCheck {
	keys := wanted(in.records, func(r hostaccounts.DNSRecordSet) bool { return r.Type == "TXT" && isDKIMName(r.Name) })
	c := WebsiteMailCheck{Check: mailCheckDKIM, Name: in.domain, Found: []string{}}
	if len(keys) == 0 {
		c.State, c.Problem = mailNotChecked, "pending"
		return c
	}
	type answer struct {
		texts  []string
		source string
		err    error
	}
	answers := make([]answer, len(keys))
	var wg sync.WaitGroup
	for i, k := range keys {
		wg.Go(func() {
			texts, source, err := ask.txt(ctx, k.Name+"."+in.domain)
			answers[i] = answer{texts, source, err}
		})
	}
	wg.Wait()
	c.Name = keys[0].Name + "." + in.domain
	var values []string
	missing, different := false, false
	c.Source = mailFromNameServer
	for i, k := range keys {
		a := answers[i]
		if a.source == mailFromResolver {
			c.Source = mailFromResolver
		}
		if dnsProblem(a.err) != "" {
			c.Name = k.Name + "." + in.domain
			return notChecked(c, a.err, "TXT record", in.admin)
		}
		values = append(values, a.texts...)
		want := dkimKey(k.Value)
		switch {
		case slices.ContainsFunc(a.texts, func(t string) bool { return dkimKey(t) == want }):
			continue
		case slices.ContainsFunc(a.texts, func(t string) bool { return dkimKey(t) != "" }):
			different = true
		default:
			missing = true
		}
		c.Records = append(c.Records, k)
		if len(c.Records) == 1 {
			c.Name = k.Name + "." + in.domain
		}
	}
	c.Found = found(values)
	switch {
	case different:
		c.State, c.Problem = mailFix, "different"
	case missing:
		c.State, c.Problem = mailFix, "missing"
	default:
		c.State = mailOK
	}
	return c
}

// dmarcPolicy is a DMARC record's p= tag, lowercase; "" without one.
func dmarcPolicy(value string) string {
	for tag := range strings.SplitSeq(value, ";") {
		name, policy, ok := strings.Cut(strings.TrimSpace(tag), "=")
		if ok && strings.TrimSpace(name) == "p" {
			return strings.ToLower(strings.TrimSpace(policy))
		}
	}
	return ""
}

// checkDMARC: the domain has one DMARC record with a policy.
func checkDMARC(ctx context.Context, ask *mailAsk, in mailHealthIn) WebsiteMailCheck {
	c := WebsiteMailCheck{Check: mailCheckDMARC, Name: "_dmarc." + in.domain, Found: []string{}}
	texts, source, err := ask.txt(ctx, c.Name)
	c.Source = source
	if dnsProblem(err) != "" {
		return notChecked(c, err, "TXT record", in.admin)
	}
	records := slices.DeleteFunc(slices.Clone(texts), func(t string) bool { return !isDMARC(t) })
	c.Found = found(records)
	ours := wanted(in.records, func(r hostaccounts.DNSRecordSet) bool { return r.Type == "TXT" && isDMARC(r.Values[0]) })
	switch {
	case len(records) == 0:
		c.State, c.Problem, c.Records = mailFix, "missing", ours
	case len(records) > 1:
		c.State, c.Problem = mailFix, "several"
	default:
		switch dmarcPolicy(records[0]) {
		case "none":
			c.State, c.Note = mailOK, "policy_none"
		case "quarantine", "reject":
			c.State = mailOK
		default:
			c.State, c.Problem, c.Technical = mailFix, "broken", "the DMARC record has no valid p= tag (none, quarantine or reject)"
		}
	}
	return c
}

// checkPTR: this server's IPv4 address has a reverse name, and that name
// leads back to the address. Asked of this server's resolver: the address's
// owner keeps that zone, not the domain.
func checkPTR(ctx context.Context, lookup DNSLookup, in mailHealthIn) WebsiteMailCheck {
	c := WebsiteMailCheck{Check: mailCheckPTR, Found: []string{}, Source: mailFromResolver}
	if !in.ours.IsValid() {
		c.State, c.Problem, c.Source = mailNotChecked, "no_address", ""
		return c
	}
	reverse, _ := dns.ReverseAddr(in.ours.String())
	c.Name = strings.TrimSuffix(reverse, ".")
	names, err := lookup.LookupAddr(ctx, in.ours.String())
	if dnsProblem(err) != "" {
		return notChecked(c, err, "PTR record", in.admin)
	}
	var hosts []string
	for _, n := range names {
		hosts = append(hosts, mxHost(n))
	}
	hosts = slices.Compact(slices.Sorted(slices.Values(hosts)))
	c.Found = found(hosts)
	fix := []WebsiteMailRecord{{Name: c.Name, Type: "PTR", Value: in.mailHost}}
	if len(hosts) == 0 {
		c.State, c.Problem, c.Records = mailFix, "missing", fix
		return c
	}
	// The mail host first, since that is the name it should have.
	slices.SortStableFunc(hosts, func(a, b string) int {
		switch {
		case a == in.mailHost:
			return -1
		case b == in.mailHost:
			return 1
		}
		return 0
	})
	for _, host := range hosts[:min(len(hosts), 4)] {
		records, err := lookup.LookupAt(ctx, netip.Addr{}, host+".", dns.TypeA)
		if dnsProblem(err) != "" {
			return notChecked(c, err, "A record of "+host, in.admin)
		}
		if slices.Contains(ipv4s(records), in.ours) {
			c.State = mailOK
			if host != in.mailHost {
				c.Note = "other_name"
			}
			return c
		}
	}
	c.State, c.Problem, c.Records = mailFix, "not_back", fix
	return c
}
