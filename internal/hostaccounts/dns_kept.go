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

// dnsChallenge is where a certificate authority reads the text that proves
// who holds a name (ACME, RFC 8555).
const dnsChallenge = "_acme-challenge."

// DNSKeep is what the host keeps names for in a zone: the website's own
// other domains, the server's own names (the panel's, and the name servers
// the panel is set to), and the server's public address, "" when it has
// none. Names outside the zone count for nothing.
type DNSKeep struct {
	Aliases []string
	Server  []string
	Address string
}

// DNSKept says why a customer may not make change in a zone holding sets,
// or "" when it may. change replaces the set of its name and type, or
// removes it when it has no values. The rule:
//
//   - at the domain, its www and each alias, no A, AAAA or CNAME: the host
//     keeps the website's address, which is IPv4 only. One that has none of
//     them yet, as an alias added after the zone was made, may be given
//     the server's own address and no other;
//   - at an in-zone name server or panel name, and at any name inside it,
//     no record at all. A TXT record at _acme-challenge inside the panel's
//     name would get its holder a certificate for the panel;
//   - no record anywhere that changes what one of those names answers, also
//     at the end of a CNAME: a wildcard, or the name a CNAME leads to.
func DNSKept(sets []DNSRecordSet, domain string, keep DNSKeep, change DNSRecordSet) string {
	return newDNSKeeper(sets, domain, keep).kept(change)
}

// DNSKeptRows says of each of a zone's sets why a customer may not remove
// it, "" when it may: what DNSKept says of removing it, and DNSKeptServer
// for the SOA and NS sets, which no request can change.
func DNSKeptRows(sets []DNSRecordSet, domain string, keep DNSKeep) []string {
	k := newDNSKeeper(sets, domain, keep)
	rows := make([]string, len(sets))
	for i, s := range sets {
		if s.Type == "SOA" || s.Type == "NS" {
			rows[i] = DNSKeptServer
		} else {
			rows[i] = k.kept(DNSRecordSet{Name: s.Name, Type: s.Type})
		}
	}
	return rows
}

// DNSWebsiteAddress says whether a record of name (relative to domain) and
// typ is the address of the website itself: of the domain, its www or one
// of its aliases.
func DNSWebsiteAddress(domain string, aliases []string, name, typ string) bool {
	return slices.Contains(dnsAddressTypes, typ) && slices.Contains(dnsWebsiteNames(domain, aliases), dnsFullName(name, domain))
}

// dnsWebsiteNames are the absolute names, without the final dot, that the
// website answers at inside its zone.
func dnsWebsiteNames(domain string, aliases []string) []string {
	names := []string{domain, "www." + domain}
	for _, a := range aliases {
		if dnsUnder(a, domain) {
			names = append(names, a)
		}
	}
	return names
}

// dnsServerNames are the names of the server itself inside the zone: those
// given, and the name servers the zone names. The domain is only ever the
// website's: as the panel's name it would keep the whole zone.
func dnsServerNames(sets []DNSRecordSet, domain string, server []string) []string {
	own := slices.Clone(server)
	for _, s := range sets {
		if s.Name == "@" && s.Type == "NS" {
			own = append(own, s.Values...)
		}
	}
	return dnsInside(own, domain)
}

// dnsInside are those of names that lie inside domain, in lowercase.
func dnsInside(names []string, domain string) []string {
	var inside []string
	for _, n := range names {
		if n = strings.ToLower(n); n != domain && dnsUnder(n, domain) {
			inside = append(inside, n)
		}
	}
	return inside
}

// dnsOthersKept says whether a customer's change would touch a name another
// account serves inside this zone: that name or one inside it, or a record
// that changes what it answers. dnsNameTakenByOther already refuses setting
// one; this also covers removing one.
func dnsOthersKept(sets []DNSRecordSet, domain string, others []string, change DNSRecordSet) bool {
	k := &dnsKeeper{domain: domain, server: dnsInside(others, domain), zone: newDNSTree(sets, domain)}
	k.guard()
	return k.kept(change) != ""
}

// dnsFullName is a record name relative to domain as an absolute one,
// without the final dot.
func dnsFullName(name, domain string) string {
	if name == "@" {
		return domain
	}
	return name + "." + domain
}

// dnsKeeper answers DNSKept for one zone. It reads the zone once, so that
// asking about every row of a full zone costs little more than one.
type dnsKeeper struct {
	domain, address string
	website, server []string
	zone            dnsTree
	guards          []dnsGuard
}

// dnsGuard is a name whose answers for types stay as they are now: once
// counting names with only names inside them as there, once not
// (dnsTree.answers).
type dnsGuard struct {
	name  string
	types []string
	now   [2]map[string]string
}

func newDNSKeeper(sets []DNSRecordSet, domain string, keep DNSKeep) *dnsKeeper {
	k := &dnsKeeper{
		domain: domain, address: keep.Address, zone: newDNSTree(sets, domain),
		website: dnsWebsiteNames(domain, keep.Aliases), server: dnsServerNames(sets, domain, keep.Server),
	}
	k.guard()
	return k
}

// guard notes what the kept names answer now. A server name keeps every
// type. Where a CNAME leads from a website's or a server's name, or from a
// name inside a server's, the addresses are kept as well, since visitors
// end there; and where a server name's certificate challenge leads, the
// text.
func (k *dnsKeeper) guard() {
	inside := slices.Clone(k.server)
	for name := range k.zone.sets {
		if slices.ContainsFunc(k.server, func(n string) bool { return name != n && dnsUnder(name, n) }) {
			inside = append(inside, name)
		}
	}
	challenges := make([]string, len(inside))
	for i, n := range inside {
		challenges[i] = dnsChallenge + n
	}
	add := func(names, types []string) {
		for _, name := range names {
			k.guards = append(k.guards, dnsGuard{name: name, types: types, now: k.zone.answersOf(name, types)})
		}
	}
	add(k.server, dnsTypes)
	add(k.zone.leadTo(slices.Concat(k.website, inside)), dnsAddressTypes)
	add(k.zone.leadTo(challenges), []string{"TXT", "CNAME"})
}

func (k *dnsKeeper) kept(change DNSRecordSet) string {
	name := dnsFullName(change.Name, k.domain)
	if slices.ContainsFunc(k.server, func(n string) bool { return dnsUnder(name, n) }) {
		return DNSKeptServer
	}
	address := slices.Contains(k.website, name) && slices.Contains(dnsAddressTypes, change.Type)
	if address && !k.addsAddress(name, change) {
		return DNSKeptWebsite
	}
	// The zone as change would leave it, while this function runs.
	values := k.zone.sets[name][change.Type]
	top := k.zone.put(name, change.Type, dnsValuesKey(change.Values))
	defer k.zone.put(name, change.Type, values)
	base, wildcard := strings.CutPrefix(name, "*.")
	if slices.ContainsFunc(k.guards, func(g dnsGuard) bool {
		if g.name == name {
			// The website's missing address, which addsAddress allows.
			return !address && k.changes(g)
		}
		// Only a wildcard, or a name that comes or goes, changes what
		// another name answers.
		return (top != "" && dnsUnder(g.name, top) || wildcard && dnsUnder(g.name, base)) && k.changes(g)
	}) {
		return DNSKeptAnswer
	}
	return ""
}

// addsAddress says whether change gives the server's address, and only
// that, to a name of the website that has no address record.
func (k *dnsKeeper) addsAddress(name string, change DNSRecordSet) bool {
	return k.address != "" && change.Type == "A" && slices.Equal(change.Values, []string{k.address}) &&
		!slices.ContainsFunc(dnsAddressTypes, func(typ string) bool { return k.zone.sets[name][typ] != "" })
}

// changes says whether g's name answers otherwise than when it was noted. A
// name with only names inside it counts as there by the standard, and in
// PowerDNS only once the zone is rectified, which it does after a change
// made over its API unless it is set not to: a difference either way counts.
func (k *dnsKeeper) changes(g dnsGuard) bool {
	after := k.zone.answersOf(g.name, g.types)
	return !maps.Equal(g.now[0], after[0]) || !maps.Equal(g.now[1], after[1])
}

// dnsTree is a zone's records for what it answers: each name's values by
// type, and how many names with records lie inside each name.
type dnsTree struct {
	domain string
	sets   map[string]map[string]string
	inside map[string]int
}

func newDNSTree(sets []DNSRecordSet, domain string) dnsTree {
	t := dnsTree{domain: domain, sets: map[string]map[string]string{}, inside: map[string]int{}}
	for _, s := range sets {
		t.put(dnsFullName(s.Name, domain), s.Type, dnsValuesKey(s.Values))
	}
	return t
}

// dnsValuesKey is a set's values as one text to compare, whatever their
// order; "" for none.
func dnsValuesKey(values []string) string {
	return strings.Join(slices.Sorted(slices.Values(values)), "\n")
}

// put makes values the set of name and typ, or removes the set when values
// is "". It gives the highest name that comes or goes with it, "" when none
// does: a name is there while it, or a name inside it, has records.
func (t dnsTree) put(name, typ, values string) string {
	had := len(t.sets[name]) > 0
	if t.sets[name] == nil {
		t.sets[name] = map[string]string{}
	}
	if t.sets[name][typ] = values; values == "" {
		delete(t.sets[name], typ)
	}
	has := len(t.sets[name]) > 0
	if had == has {
		return ""
	}
	step := 1
	if had {
		step = -1
	}
	top, alone := name, t.inside[name] == 0
	for up := dnsParent(name); dnsUnder(up, t.domain); up = dnsParent(up) {
		others := t.inside[up]
		if had {
			others--
		}
		if alone = alone && others == 0 && len(t.sets[up]) == 0; alone {
			top = up
		}
		t.inside[up] += step
	}
	return top
}

func dnsParent(name string) string {
	_, up, _ := strings.Cut(name, ".")
	return up
}

// answers gives what name answers, by type: its own records, or those of
// the wildcard that stands in for a name that is not there (RFC 4592). above
// counts a name that only has names inside it as there.
func (t dnsTree) answers(name string, above bool) map[string]string {
	there := func(n string) bool { return len(t.sets[n]) > 0 || above && t.inside[n] > 0 }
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

// answersOf is a copy of answers for types, for both values of above.
func (t dnsTree) answersOf(name string, types []string) (out [2]map[string]string) {
	for i, above := range []bool{true, false} {
		out[i] = maps.Clone(t.answers(name, above))
		maps.DeleteFunc(out[i], func(typ, _ string) bool { return !slices.Contains(types, typ) })
	}
	return out
}

// leadTo are names and every name inside the zone that a CNAME leads to
// from one of them, each once.
func (t dnsTree) leadTo(names []string) []string {
	var out []string
	seen := map[string]bool{}
	add := func(name string) {
		if dnsUnder(name, t.domain) && !seen[name] {
			seen[name] = true
			out = append(out, name)
		}
	}
	for _, name := range names {
		add(name)
	}
	for i := 0; i < len(out); i++ {
		for _, above := range []bool{true, false} {
			add(strings.ToLower(t.answers(out[i], above)["CNAME"]))
		}
	}
	return out
}
