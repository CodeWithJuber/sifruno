package olsweb

import (
	"bytes"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// The web application firewall (WAF) is OpenLiteSpeed's own ModSecurity
// module (mod_security.so from the ols-modsecurity package, libmodsecurity
// v3) with the OWASP Core Rule Set v4 at paranoia level 1. The installer
// (--waf) puts the rule set and WAFConfigFile in WAFRoot; what is rendered
// here only turns the module on for the server and says, per website,
// whether it stays on and which rules it leaves out.
//
// Seen 2027-01-01 with the official AlmaLinux 9 packages openlitespeed
// 1.9.6-2 and ols-modsecurity 1.9.6-1 (libmodsecurity 3.0.18) and CRS
// 4.32.0, in a lab with a stand-in application behind a proxy context
// (docs/proofs/security-waf-lab): the module block below in an included
// file loads the rule set; with WAFConfigFile's request-body settings the
// SQL injection in a query string, a form body, a JSON body and a multipart
// body is refused with 403 ("Block") and only logged ("Detect only"); a
// vhost's "modsecurity off" turns it off for that website alone; a vhost's
// SecRuleRemoveById with several IDs on one line leaves those rules out for
// that website alone; removing rule 9507099 on one website keeps the
// WordPress exclusion plugin on there while every other website has it off;
// a changed SecRuleEngine line takes effect at a graceful restart. A
// SecAuditLog line in a vhost's rules stopped that website's requests from
// being logged anywhere, so the audit log is the server's only and a
// website's entries are told apart by their host name. The broker renders
// the module block only while the firewall's files are there
// (hostaccounts FirewallReady), and the installer's phpMyAdmin and webmail
// vhosts carry their own "modsecurity off".

const (
	// WAFRoot holds the rule set and WAFConfigFile. The installer makes it
	// and its files root's own; no tenant path is named in it.
	WAFRoot = "/etc/sifruno/waf"
	// WAFConfigFile is the installer's base file: request-body inspection,
	// the JSON and XML body processors, the audit log, then the rule set's
	// setup, the WordPress exclusion plugin (off unless a vhost removes
	// WAFWordPressRule) and the rules. It sets no SecRuleEngine: the server's
	// module block does (WAF.Mode).
	WAFConfigFile = WAFRoot + "/sifruno-waf.conf"
	// WAFWordPressRule is the CRS WordPress exclusion plugin's rule that
	// removes its exclusions when the plugin is off. WAFConfigFile turns the
	// plugin off for every website; a WordPress website's vhost removes this
	// rule, which keeps the exclusions on there. A rule removed in a vhost
	// is left out whatever the order of the rules.
	WAFWordPressRule = 9507099
	// MaxWAFRulesOff bounds the rules one website leaves out. They are
	// written on one line; a module block takes 300 settings
	// (src/lsiapi/modulemanager.h MAX_MODULE_CONFIG_LINES).
	MaxWAFRulesOff = 50
)

// WAF modes: "detect" logs what a rule matched and lets the request through,
// "block" refuses it with 403.
const (
	WAFDetect = "detect"
	WAFBlock  = "block"
)

// WAF turns the firewall on for the server. Nil renders no module block, and
// every website's WAF settings are then left out.
type WAF struct {
	Mode string `json:"mode"`
}

// SiteWAF is one website's WAF settings. They are rendered only while the
// server's WAF is on, and not for a suspended website, which refuses every
// request anyway.
type SiteWAF struct {
	// Off turns the WAF off for this website.
	Off bool `json:"off,omitempty"`
	// RulesOff are the rules this website leaves out, sorted, each once,
	// each in WAFRuleAllowed's range.
	RulesOff []int `json:"rules_off,omitempty"`
	// WordPress keeps the WordPress exclusion plugin on for this website.
	WordPress bool `json:"wordpress,omitempty"`
}

// WAFRuleAllowed reports whether a website may leave rule id out: the rule
// set's attack rules (911000-944999) and its response rules
// (950000-956999). The initialization, the blocking evaluation and the
// correlation rules are not in it, nor any rule outside the rule set:
// leaving those out is "Off", not one rule.
func WAFRuleAllowed(id int) bool {
	return (id >= 911000 && id <= 944999) || (id >= 950000 && id <= 956999)
}

func validateWAF(w *WAF) error {
	if w == nil {
		return nil
	}
	if w.Mode != WAFDetect && w.Mode != WAFBlock {
		return fieldErr("waf.mode", "must be %q or %q", WAFDetect, WAFBlock)
	}
	return nil
}

func validateSiteWAF(field string, w SiteWAF) error {
	if len(w.RulesOff) > MaxWAFRulesOff {
		return fieldErr(field+".waf.rules_off", "at most %d rules", MaxWAFRulesOff)
	}
	for i, id := range w.RulesOff {
		if !WAFRuleAllowed(id) {
			return fieldErr(fmt.Sprintf("%s.waf.rules_off[%d]", field, i), "must be a rule from 911000 to 944999 or 950000 to 956999")
		}
		if i > 0 && w.RulesOff[i-1] >= id {
			return fieldErr(fmt.Sprintf("%s.waf.rules_off[%d]", field, i), "must be sorted, each once")
		}
	}
	return nil
}

// renderServerWAF writes the server-level module block: the engine's mode
// first, then WAFConfigFile.
func renderServerWAF(b *bytes.Buffer, w *WAF) {
	if w == nil {
		return
	}
	engine := "On"
	if w.Mode == WAFDetect {
		engine = "DetectionOnly"
	}
	b.WriteString("\nmodule mod_security {\n")
	kv(b, "modsecurity", "on")
	kv(b, "modsecurity_rules", "`")
	b.WriteString("SecRuleEngine " + engine + "\n`\n")
	kv(b, "modsecurity_rules_file", WAFConfigFile)
	kv(b, "ls_enabled", "1")
	b.WriteString("}\n")
}

// renderSiteWAF writes a website's module block when it differs from the
// server's: off, or rules left out, or the WordPress exclusions kept on.
func renderSiteWAF(b *bytes.Buffer, v site) {
	if !v.waf || v.Suspended {
		return
	}
	w := v.WAF
	if w.Off {
		b.WriteString("\nmodule mod_security {\n")
		kv(b, "modsecurity", "off")
		kv(b, "ls_enabled", "1")
		b.WriteString("}\n")
		return
	}
	ids := slices.Clone(w.RulesOff)
	if w.WordPress {
		ids = append([]int{WAFWordPressRule}, ids...)
	}
	if len(ids) == 0 {
		return
	}
	words := make([]string, len(ids))
	for i, id := range ids {
		words[i] = strconv.Itoa(id)
	}
	b.WriteString("\nmodule mod_security {\n")
	kv(b, "modsecurity_rules", "`")
	b.WriteString("SecRuleRemoveById " + strings.Join(words, " ") + "\n`\n")
	kv(b, "ls_enabled", "1")
	b.WriteString("}\n")
}
