package hostaccounts

import (
	"context"
	"errors"
	"net"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"sifruno/internal/olsweb"
)

// The web application firewall: OpenLiteSpeed's ModSecurity module with the
// OWASP Core Rule Set, which the installer's --waf puts on the server
// (scripts/install/waf, docs/proofs/security-waf-lab). The broker keeps
// three things, in firewallBucket, and renders them through olsweb (waf.go):
//
//   - the server's setting: on or off (off until an admin turns it on), and
//     "detect" (log only) or "block";
//   - each website's own: the firewall off for it, rule IDs left out for it
//     (numbers in olsweb.WAFRuleAllowed's ranges only, never text), and
//     whether it runs WordPress, which keeps the rule set's WordPress
//     exclusion plugin on for it;
//   - nothing else: what the firewall matched is read from its audit log,
//     the one file below (firewall_log.go), into a short list of recent
//     events per website held in memory.
//
// Each setting carries a revision a change must name. A change is written
// to the bucket with the setting it replaces before the web config changes,
// and that note goes once the config is in force (store_firewall.go), so a
// broker stopped half way puts the config in line at its next start.

// FirewallRuleSet is the rule set the installer puts in olsweb.WAFRoot.
const FirewallRuleSet = "OWASP CRS 4.32.0"

// firewallModule is OpenLiteSpeed's ModSecurity module (the ols-modsecurity
// package); firewallLogDir and firewallLog the audit log sifruno-waf.conf
// names. Only root may enter the folder; OpenLiteSpeed opens the file as
// root before it gives up root.
const (
	firewallModule = olsweb.ServerRoot + "/modules/mod_security.so"
	firewallLogDir = "/var/log/sifruno-waf"
	firewallLog    = firewallLogDir + "/audit.log"
)

const (
	// maxFirewallEvents is how many matched requests an answer holds,
	// newest first.
	maxFirewallEvents = 100
	// What one event holds at most: the rules it matched, and the length
	// of each text in it. The audit log cuts a rule's data and the
	// address asked for at 200 characters already (sifruno-waf.conf).
	maxFirewallEventRules = 12
	maxFirewallURI        = 512
	maxFirewallMessage    = 200
	maxFirewallData       = 256
	// maxFirewallAnswer bounds an events answer: every event at its
	// longest, each byte written as JSON's longest escape.
	maxFirewallAnswer = maxFirewallEvents * 6 * (maxFirewallURI + 512 + maxFirewallEventRules*(maxFirewallMessage+maxFirewallData+64))
	// maxFirewallWordPressSites bounds the WordPress websites one server
	// change names.
	maxFirewallWordPressSites = MaxAccounts
)

// ErrFirewallOff: this server was not set up with the firewall (the
// installer's --waf).
var ErrFirewallOff = errors.New("the web application firewall is not set up on this server")

// ErrFirewallMissing: the module, the base file or the rule set is not on
// the server, or is not root's alone, so the firewall cannot be turned on.
var ErrFirewallMissing = errors.New("the web application firewall's files are missing")

// Firewall is the server's setting.
type Firewall struct {
	// Offered: the server was set up with the firewall; without it nothing
	// else here can change.
	Offered bool `json:"offered"`
	// Ready: its module, the base file and the rule set are on the server.
	// While it is false the server's module block is not rendered: a
	// firewall that is on but not ready protects nothing, and the page
	// says so.
	Ready   bool   `json:"ready"`
	Enabled bool   `json:"enabled"`
	Mode    string `json:"mode"`
	RuleSet string `json:"rule_set"`
	// CustomersMayChange: a website's customer (or reseller) may change the
	// firewall on its website. On until an admin turns it off; the panel's
	// API refuses their changes while it is off.
	CustomersMayChange bool   `json:"customers_may_change"`
	Revision           uint64 `json:"revision"`
}

// FirewallInput changes the server's setting. WordPressSites names the
// websites that run WordPress, which then keep the WordPress exclusion
// plugin on; one the broker does not know is left out. CustomersMayChange
// nil leaves that setting as it is.
type FirewallInput struct {
	Enabled            *bool    `json:"enabled"`
	Mode               string   `json:"mode"`
	CustomersMayChange *bool    `json:"customers_may_change,omitempty"`
	WordPressSites     []string `json:"wordpress_sites"`
	ExpectedRevision   uint64   `json:"expected_revision"`
	Reason             string   `json:"reason"`
}

// SiteFirewall is one website's own setting.
type SiteFirewall struct {
	Off       bool   `json:"off"`
	RulesOff  []int  `json:"rules_off"`
	WordPress bool   `json:"wordpress"`
	Revision  uint64 `json:"revision"`
}

// SiteFirewallInput changes one website's setting; RulesOff replaces the
// list, in any order.
type SiteFirewallInput struct {
	Off              *bool  `json:"off"`
	RulesOff         []int  `json:"rules_off"`
	WordPress        *bool  `json:"wordpress"`
	ExpectedRevision uint64 `json:"expected_revision"`
	Reason           string `json:"reason"`
}

// FirewallEvent is one request the firewall matched, as its audit log has
// it. Detected: no rule refused it, so the request went on (Detect only, or
// a score under the rule set's limit); otherwise it was refused with
// Status. Method, URI and Status are empty and 0 where the log does not
// have them. Summary: the log kept no rule's message for it, which is so
// for a request that matched so many rules that their messages could be
// large (sifruno-waf.conf, rule 200031); Rules is empty, and so are Method,
// URI and Status then.
type FirewallEvent struct {
	At       time.Time      `json:"at"`
	Host     string         `json:"host"`
	Address  string         `json:"address"`
	Method   string         `json:"method"`
	URI      string         `json:"uri"`
	Status   int            `json:"status"`
	Detected bool           `json:"detected"`
	ID       string         `json:"id"`
	Rules    []FirewallRule `json:"rules"`
	Summary  bool           `json:"summary,omitempty"`
}

// FirewallRule is one rule a request matched: its ID, the rule set's
// message, and the part of the request it matched, cut short, with the
// value of a password, a cookie or such a header replaced by
// firewallHidden (firewall_log.go).
type FirewallRule struct {
	ID      int    `json:"id"`
	Message string `json:"message"`
	Data    string `json:"data,omitempty"`
}

// FirewallEvents are the recent events, newest first. More: older matched
// requests were dropped from the list the broker keeps, or may be in the
// log from before the broker started reading it.
type FirewallEvents struct {
	Items []FirewallEvent `json:"items"`
	More  bool            `json:"more"`
}

// FirewallService is the broker's firewall surface.
type FirewallService interface {
	Firewall(ctx context.Context) (Firewall, error)
	SetFirewall(ctx context.Context, in FirewallInput, actor string) (Firewall, error)
	FirewallEvents(ctx context.Context) (FirewallEvents, error)
	SiteFirewall(ctx context.Context, id string) (SiteFirewall, error)
	SetSiteFirewall(ctx context.Context, id string, in SiteFirewallInput, actor string) (SiteFirewall, error)
	SiteFirewallEvents(ctx context.Context, id string) (FirewallEvents, error)
}

// firewallSystem is what the firewall needs of the server (nil without
// --waf): the server setting for the next render, the check that the
// module, the base file and the rule set are there, the audit log's bytes
// since the last read, and its rotation (firewall_log.go).
type firewallSystem interface {
	SetFirewall(*olsweb.WAF)
	FirewallReady() error
	FirewallLogSince(from firewallLogPos, limit int64) ([]byte, firewallLogPos, bool, error)
	FirewallLogRotate(at firewallLogPos) error
}

func validFirewallMode(mode string) bool { return mode == olsweb.WAFDetect || mode == olsweb.WAFBlock }

func validFirewallInput(in FirewallInput, actor string) bool {
	if in.Enabled == nil || !validFirewallMode(in.Mode) || in.ExpectedRevision == 0 || !validText(in.Reason, 200) || !validText(actor, 120) || len(in.WordPressSites) > maxFirewallWordPressSites {
		return false
	}
	return !slices.ContainsFunc(in.WordPressSites, func(id string) bool { return !idPattern.MatchString(id) })
}

// validRulesOff: rule IDs of the allowed ranges, each once, at most
// olsweb.MaxWAFRulesOff.
func validRulesOff(ids []int) bool {
	if len(ids) > olsweb.MaxWAFRulesOff {
		return false
	}
	seen := map[int]bool{}
	for _, id := range ids {
		if !olsweb.WAFRuleAllowed(id) || seen[id] {
			return false
		}
		seen[id] = true
	}
	return true
}

func validSiteFirewallInput(in SiteFirewallInput, actor string) bool {
	return in.Off != nil && in.WordPress != nil && in.RulesOff != nil && validRulesOff(in.RulesOff) && in.ExpectedRevision != 0 && validText(in.Reason, 200) && validText(actor, 120)
}

func validFirewall(f Firewall) bool {
	return (f.Mode == "" || validFirewallMode(f.Mode)) && f.Revision != 0 && (f.RuleSet == FirewallRuleSet || f.RuleSet == "") && (!f.Enabled || f.Offered && validFirewallMode(f.Mode))
}

func validSiteFirewall(f SiteFirewall) bool {
	return f.RulesOff != nil && validRulesOff(f.RulesOff) && slices.IsSorted(f.RulesOff) && f.Revision != 0
}

func validFirewallEvents(e FirewallEvents) bool {
	if e.Items == nil || len(e.Items) > maxFirewallEvents {
		return false
	}
	return !slices.ContainsFunc(e.Items, func(v FirewallEvent) bool { return !validFirewallEvent(v) })
}

func validFirewallEvent(v FirewallEvent) bool {
	if v.At.IsZero() || !validFirewallHost(v.Host) || net.ParseIP(v.Address) == nil || v.Method != "" && !firewallWord(v.Method, 16) || !firewallText(v.URI, maxFirewallURI, false) || v.Status != 0 && (v.Status < 100 || v.Status > 599) || !firewallWord(v.ID, 64) || len(v.Rules) > maxFirewallEventRules {
		return false
	}
	if v.Summary != (len(v.Rules) == 0) {
		return false
	}
	return !slices.ContainsFunc(v.Rules, func(r FirewallRule) bool {
		return r.ID <= 0 || r.ID > 99999999 || !firewallText(r.Message, maxFirewallMessage, true) || r.Data != "" && !firewallText(r.Data, maxFirewallData, true)
	})
}

// validFirewallHost: a host name as a visitor sent it, lower case, without
// a port; the audit log has it from the request.
func validFirewallHost(h string) bool {
	return h != "" && len(h) <= 253 && !strings.ContainsFunc(h, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '.' || r == '-' || r == '_' || r == ':' || r == '[' || r == ']')
	})
}

func firewallWord(s string, max int) bool {
	return s != "" && len(s) <= max && !strings.ContainsFunc(s, func(r rune) bool {
		return !(r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '.' || r == '-' || r == '_')
	})
}

// firewallOdd: a control character, or a format character (unicode.Cf:
// the bidirectional overrides and isolates, zero-width characters), which
// could make a text from a request read as something else.
func firewallOdd(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) }

func firewallText(s string, max int, required bool) bool {
	return (s != "" || !required) && len(s) <= max && utf8.ValidString(s) && !strings.ContainsFunc(s, firewallOdd)
}

// firewallClean makes a text from the audit log one line of valid UTF-8 of
// at most max bytes, without control or format characters.
func firewallClean(s string, max int) string {
	s = strings.ToValidUTF8(s, "\uFFFD")
	s = strings.Map(func(r rune) rune {
		switch {
		case unicode.IsControl(r):
			return ' '
		case unicode.Is(unicode.Cf, r):
			return -1
		}
		return r
	}, s)
	s = strings.TrimSpace(s)
	if len(s) > max {
		cut := max - len("…")
		for cut > 0 && !utf8.RuneStart(s[cut]) {
			cut--
		}
		s = s[:cut] + "…"
	}
	return s
}

// siteHosts are the host names a website answers to: each of its domains,
// with and without www.
func siteHosts(r record) map[string]bool {
	names, _ := siteNames(r)
	out := map[string]bool{}
	for _, d := range names {
		d = strings.ToLower(domainKey(d))
		out[d], out["www."+d] = true, true
	}
	return out
}
