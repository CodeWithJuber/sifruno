package hostaccounts

import (
	"maps"
	"slices"
	"strings"
)

// What a customer may not change in its own website's zone (issue #159).
// The host keeps every name the server itself depends on; every other name
// in the zone, and mail and text records at the website's names, are the
// customer's. The broker checks this against the zone it has just read
// (setDNSRecords), and the panel marks the same rows with the same rule.

// Why the host keeps a record (DNSKept).
const (
	// DNSKeptWebsite: the website's address at a name it serves.
	DNSKeptWebsite = "website"
	// DNSKeptServer: a name server's name, or the panel's, or one inside it.
	DNSKeptServer = "server"
	// DNSKeptAnswer: a record of another name that decides what one of
	// those names answers, such as a wildcard standing in for it.
	DNSKeptAnswer = "answer"
)

// dnsAddressTypes decide where a name's visitors go.
var dnsAddressTypes = []string{"A", "AAAA", "CNAME"}

// DNSKept says why a customer may not make change in a zone holding sets,
// or "" when it may. change replaces the set of its name and type, or
// removes it when it has no values. aliases are the website's own other
// domains and panelHosts the panel's own names; those outside the zone
// count for nothing. The rule:
//
//   - at the domain, its www and each alias, no A, AAAA or CNAME: the host
//     keeps the website's address, which is IPv4 only;
//   - at an in-zone name server or panel name, and at any name inside it,
//     no record at all. A TXT record at _acme-challenge inside the panel's
//     name would get its holder a certificate for the panel;
//   - no record anywhere that changes what one of those names answers.
func DNSKept(sets []DNSRecordSet, domain string, aliases, panelHosts []string, change DNSRecordSet) string {
	website, server := dnsKeptNames(sets, domain, aliases, panelHosts)
	name := dnsFullName(change.Name, domain)
	if slices.ContainsFunc(server, func(n string) bool { return dnsUnder(name, n) }) {
		return DNSKeptServer
	}
	if slices.Contains(website, name) && slices.Contains(dnsAddressTypes, change.Type) {
		return DNSKeptWebsite
	}
	before, after := dnsBeforeAfter(sets, domain, change)
	if slices.ContainsFunc(website, func(n string) bool { return dnsAnswerChanges(before, after, n, dnsAddressTypes) }) ||
		slices.ContainsFunc(server, func(n string) bool { return dnsAnswerChanges(before, after, n, dnsTypes) }) {
		return DNSKeptAnswer
	}
	return ""
}

// dnsKeptNames are the absolute names, without the final dot, that the host
// keeps: those the website answers at, and those of the server itself (the
// name servers the zone names, and the panel's own names). The domain is
// only ever the website's: as the panel's name it would keep the whole zone.
func dnsKeptNames(sets []DNSRecordSet, domain string, aliases, panelHosts []string) (website, server []string) {
	website = []string{domain, "www." + domain}
	for _, a := range aliases {
		if dnsUnder(a, domain) {
			website = append(website, a)
		}
	}
	own := slices.Clone(panelHosts)
	for _, s := range sets {
		if s.Name == "@" && s.Type == "NS" {
			own = append(own, s.Values...)
		}
	}
	for _, n := range own {
		if n = strings.ToLower(n); n != domain && dnsUnder(n, domain) {
			server = append(server, n)
		}
	}
	return website, server
}

// dnsOthersKept says whether a customer's change would touch a name another
// account serves inside this zone: that name or one inside it, or a record
// that changes what it answers. dnsNameTakenByOther already refuses setting
// one; this also covers removing one.
func dnsOthersKept(sets []DNSRecordSet, domain string, others []string, change DNSRecordSet) bool {
	name := dnsFullName(change.Name, domain)
	before, after := dnsBeforeAfter(sets, domain, change)
	return slices.ContainsFunc(others, func(n string) bool {
		return n != domain && dnsUnder(n, domain) && (dnsUnder(name, n) || dnsAnswerChanges(before, after, n, dnsTypes))
	})
}

// dnsFullName is a record name relative to domain as an absolute one,
// without the final dot.
func dnsFullName(name, domain string) string {
	if name == "@" {
		return domain
	}
	return name + "." + domain
}

// dnsTree is a zone's records for what it answers: each name's values by
// type, and the names that others lie inside.
type dnsTree struct {
	domain string
	sets   map[string]map[string]string
	above  map[string]bool
}

// dnsBeforeAfter is the zone as it is and as change would leave it.
func dnsBeforeAfter(sets []DNSRecordSet, domain string, change DNSRecordSet) (before, after dnsTree) {
	next := slices.DeleteFunc(slices.Clone(sets), func(s DNSRecordSet) bool { return s.Name == change.Name && s.Type == change.Type })
	if len(change.Values) > 0 {
		next = append(next, change)
	}
	return newDNSTree(sets, domain), newDNSTree(next, domain)
}

func newDNSTree(sets []DNSRecordSet, domain string) dnsTree {
	t := dnsTree{domain: domain, sets: map[string]map[string]string{}, above: map[string]bool{}}
	for _, s := range sets {
		name := dnsFullName(s.Name, domain)
		if t.sets[name] == nil {
			t.sets[name] = map[string]string{}
		}
		t.sets[name][s.Type] = strings.Join(slices.Sorted(slices.Values(s.Values)), "\n")
		for up := dnsParent(name); dnsUnder(up, domain); up = dnsParent(up) {
			t.above[up] = true
		}
	}
	return t
}

func dnsParent(name string) string {
	_, up, _ := strings.Cut(name, ".")
	return up
}

// answers gives what name answers, by type: its own records, or those of
// the wildcard that stands in for a name that is not there (RFC 4592). above
// counts a name that only has names inside it as there.
func (t dnsTree) answers(name string, above bool) map[string]string {
	there := func(n string) bool { return len(t.sets[n]) > 0 || above && t.above[n] }
	if there(name) {
		return t.sets[name]
	}
	for up := dnsParent(name); dnsUnder(up, t.domain); up = dnsParent(up) {
		if wildcard := t.sets["*."+up]; len(wildcard) > 0 {
			return wildcard
		}
		if there(up) {
			return nil
		}
	}
	return nil
}

// dnsAnswerChanges says whether name's answer for any of types differs. A
// name with only names inside it counts as there by the standard, and in
// PowerDNS only once the zone is rectified, which it does after a change
// made over its API unless it is set not to: a difference either way counts.
func dnsAnswerChanges(before, after dnsTree, name string, types []string) bool {
	return slices.ContainsFunc([]bool{true, false}, func(above bool) bool {
		b, a := maps.Clone(before.answers(name, above)), maps.Clone(after.answers(name, above))
		other := func(typ string, _ string) bool { return !slices.Contains(types, typ) }
		maps.DeleteFunc(b, other)
		maps.DeleteFunc(a, other)
		return !maps.Equal(b, a)
	})
}
