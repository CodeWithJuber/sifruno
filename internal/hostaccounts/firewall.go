package hostaccounts

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"slices"
	"strconv"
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
//     the one file below, a line limit and a byte limit at a time.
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
	// maxFirewallLogBytes is how much of the end of the audit log one read
	// looks at; maxFirewallEvents how many matched requests it answers,
	// newest first.
	maxFirewallLogBytes = 4 << 20
	maxFirewallEvents   = 100
	// What one event holds at most: the rules it matched, and the length
	// of each text in it.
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

// ErrFirewallMissing: the module or the rule set's config is not on the
// server, or is not root's alone, so the firewall cannot be turned on.
var ErrFirewallMissing = errors.New("the web application firewall's files are missing")

// Firewall is the server's setting.
type Firewall struct {
	// Offered: the server was set up with the firewall; without it nothing
	// else here can change.
	Offered bool `json:"offered"`
	// Ready: its module and the rule set's config are on the server.
	Ready    bool   `json:"ready"`
	Enabled  bool   `json:"enabled"`
	Mode     string `json:"mode"`
	RuleSet  string `json:"rule_set"`
	Revision uint64 `json:"revision"`
}

// FirewallInput changes the server's setting. WordPressSites names the
// websites that run WordPress, which then keep the WordPress exclusion
// plugin on; one the broker does not know is left out.
type FirewallInput struct {
	Enabled          *bool    `json:"enabled"`
	Mode             string   `json:"mode"`
	WordPressSites   []string `json:"wordpress_sites"`
	ExpectedRevision uint64   `json:"expected_revision"`
	Reason           string   `json:"reason"`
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
// it. Detected: the firewall only logged it (Detect only) and the request
// went on; otherwise it was refused with Status.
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
}

// FirewallRule is one rule a request matched: its ID, the rule set's
// message, and the part of the request it matched, cut short.
type FirewallRule struct {
	ID      int    `json:"id"`
	Message string `json:"message"`
	Data    string `json:"data,omitempty"`
}

// FirewallEvents is the end of the audit log, newest first. More: older
// matched requests are in the part read, or before it.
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
// module and the config are there, and the end of the audit log.
type firewallSystem interface {
	SetFirewall(*olsweb.WAF)
	FirewallReady() error
	FirewallLog() ([]byte, bool, error)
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
	if v.At.IsZero() || !validFirewallHost(v.Host) || net.ParseIP(v.Address) == nil || !firewallWord(v.Method, 16) || !firewallText(v.URI, maxFirewallURI, true) || v.Status < 100 || v.Status > 599 || !firewallWord(v.ID, 64) || len(v.Rules) == 0 || len(v.Rules) > maxFirewallEventRules {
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

func firewallText(s string, max int, required bool) bool {
	return (s != "" || !required) && len(s) <= max && utf8.ValidString(s) && !strings.ContainsFunc(s, unicode.IsControl)
}

// firewallClean makes a text from the audit log one line of valid UTF-8 of
// at most max bytes.
func firewallClean(s string, max int) string {
	s = strings.ToValidUTF8(s, "\uFFFD")
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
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

// auditEntry is what the firewall reads of one line of the audit log
// (libmodsecurity's JSON format, parts A, H and Z).
type auditEntry struct {
	Transaction struct {
		ClientIP  string `json:"client_ip"`
		TimeStamp string `json:"time_stamp"`
		UniqueID  string `json:"unique_id"`
		Request   struct {
			Method   string `json:"method"`
			Hostname string `json:"hostname"`
			URI      string `json:"uri"`
		} `json:"request"`
		Response struct {
			HTTPCode int `json:"http_code"`
		} `json:"response"`
		Producer struct {
			Engine string `json:"secrules_engine"`
		} `json:"producer"`
		Messages []struct {
			Message string `json:"message"`
			Details struct {
				RuleID string `json:"ruleId"`
				Data   string `json:"data"`
			} `json:"details"`
		} `json:"messages"`
	} `json:"transaction"`
}

// auditTimeLayout is libmodsecurity's time_stamp, in the server's zone:
// "Fri Jan  1 11:02:56 2027".
const auditTimeLayout = "Mon Jan _2 15:04:05 2006"

// parseAuditLine reads one line of the audit log. A line that is not an
// entry, or an entry no rule matched (a status the log keeps on its own),
// is not an event.
func parseAuditLine(line []byte, zone *time.Location) (FirewallEvent, bool) {
	var e auditEntry
	if len(line) == 0 || line[0] != '{' || json.Unmarshal(line, &e) != nil {
		return FirewallEvent{}, false
	}
	t := e.Transaction
	at, err := time.ParseInLocation(auditTimeLayout, t.TimeStamp, zone)
	if err != nil {
		return FirewallEvent{}, false
	}
	host := strings.ToLower(t.Request.Hostname)
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	address := net.ParseIP(t.ClientIP)
	if address == nil {
		return FirewallEvent{}, false
	}
	v := FirewallEvent{At: at.UTC(), Host: host, Address: address.String(), Method: t.Request.Method, URI: firewallClean(t.Request.URI, maxFirewallURI),
		Status: t.Response.HTTPCode, Detected: t.Producer.Engine == "DetectionOnly", ID: t.UniqueID, Rules: []FirewallRule{}}
	for _, m := range t.Messages {
		id, err := strconv.Atoi(m.Details.RuleID)
		if err != nil || id <= 0 || id > 99999999 || len(v.Rules) == maxFirewallEventRules {
			continue
		}
		// A rule can match twice (930110 on two arguments): once is enough.
		if slices.ContainsFunc(v.Rules, func(r FirewallRule) bool { return r.ID == id }) {
			continue
		}
		msg := firewallClean(m.Message, maxFirewallMessage)
		if msg == "" {
			msg = "Rule " + strconv.Itoa(id)
		}
		v.Rules = append(v.Rules, FirewallRule{ID: id, Message: msg, Data: firewallClean(m.Details.Data, maxFirewallData)})
	}
	if !validFirewallEvent(v) {
		return FirewallEvent{}, false
	}
	return v, true
}

// firewallEvents reads the end of the audit log, newest first: at most
// maxFirewallEvents events for which keep says yes. truncated: the log
// was longer than the part read.
func firewallEvents(tail []byte, truncated bool, zone *time.Location, keep func(FirewallEvent) bool) FirewallEvents {
	out := FirewallEvents{Items: []FirewallEvent{}, More: truncated}
	if truncated {
		// The first piece is a partial line.
		if i := bytes.IndexByte(tail, '\n'); i >= 0 {
			tail = tail[i+1:]
		} else {
			tail = nil
		}
	}
	for len(tail) > 0 {
		i := bytes.LastIndexByte(tail[:len(tail)-1], '\n')
		line := bytes.TrimSpace(tail[i+1:])
		tail = tail[:max(i, 0)]
		if i < 0 {
			tail = nil
		}
		v, ok := parseAuditLine(line, zone)
		if !ok || !keep(v) {
			continue
		}
		if len(out.Items) == maxFirewallEvents {
			out.More = true
			break
		}
		out.Items = append(out.Items, v)
	}
	return out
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
