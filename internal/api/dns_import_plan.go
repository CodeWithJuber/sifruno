package api

import (
	"errors"
	"net/netip"
	"slices"
	"strings"

	"sifruno/internal/hostaccounts"
	"sifruno/internal/zonefile"
)

// What importing a zone file into a hosted zone would do (issue #159): a
// row for each record set of the file, ticked, unticked or left out, with
// the reason. The file says what the domain's records meant where they
// stood. Here three of them mean something else, because the domain now
// leads to this server: a name that follows the domain, an MX record that
// names it, and an SPF record's a and mx. Such a record is never offered as
// it stands without a word: where the file has the old server's address, it
// is offered written so that it still means the old server.

// WebsiteDNSImportRecord is one record set of the file and what taking it
// would do.
type WebsiteDNSImportRecord struct {
	Name    string   `json:"name" doc:"Relative to the domain, @ for the domain itself; the full name for one outside it."`
	Outside bool     `json:"outside" doc:"The name is no name of the domain."`
	Type    string   `json:"type"`
	TTL     uint32   `json:"ttl"`
	State   string   `json:"state" enum:"new,adds,replaces,same,left_out" doc:"new: nothing stands there. adds: the values there stay and these join them. replaces: values there go. same: it is there already. left_out: it cannot be taken; note says why."`
	File    []string `json:"file" doc:"What the file has. For a record written in another way than the file does, its type too, as CNAME example.com; empty for one the file does not have, which the MX record needs."`
	Current []string `json:"current" doc:"What the zone has at this name and type now."`
	After   []string `json:"after" doc:"What the set would hold; empty when same or left_out."`
	Take    bool     `json:"take" doc:"Ticked at first. Only what neither changes a record that is there nor needs a second look is."`
	Note    string   `json:"note,omitempty" doc:"Why it is left out or not ticked, or what to know about it."`
}

const (
	importOutside     = "This name is not part of the website's domain."
	importSOA         = "This server writes the zone's SOA record itself."
	importNS          = "The zone names this server's own name servers."
	importNSBelow     = "The panel cannot hand a part of the domain to other name servers yet."
	importNoType      = "The panel does not host records of this type yet."
	importCPanelSRV   = "It tells programs where to find cPanel's services, and there is no cPanel here."
	importCPanel      = "cPanel makes this name for its own pages and services, and there is no cPanel here. Tick it only if you still use it on the old server."
	importProof       = "This was a one-time proof for a certificate or for cPanel. Nothing needs it any more."
	importName        = "A name may hold the letters a to z, digits, hyphens and underscores here. Write a name in another alphabet in its xn-- form."
	importDot         = "The file has no dot at the end of this name, so the domain is in it twice. Correct the file, or add the record by hand."
	importNoMail      = "It says that the domain takes no mail, which the panel cannot write yet."
	importText        = "A text may hold plain letters, digits and signs here, at most 4,000 of them."
	importValue       = "A value of this record is not one the DNS server here takes."
	importTooLarge    = "It has more values than one record may hold here: at most 100, and 16 KiB together."
	importCNAMEFile   = "The file has other records at this name, and a CNAME record must be the only one."
	importCNAMEThere  = "A CNAME record stands at this name, and nothing else may share it. Remove that one first if you want this one."
	importOthersThere = "Other records stand at this name, and a CNAME record must be the only one. Remove them first if you want this one."
	importNameTaken   = "Another website on this server uses this name."
	importWebsite     = "The website is on this server now, so its address here stays."
	importWebsiteSix  = "The website is served over IPv4 here. This address would send some of its visitors to the old server."
	importKept        = "Your host keeps this name, so it stays as it is."
	importKeptAnswer  = "It would change what the website's own names or your host's names answer, so it is left out. Add a record for each name you need instead."
	importServer      = "This is a name of this server itself: a name server, the panel or the mail server. Tick it only if you mean to change that."
	importAnswer      = "It changes what names of the website or of this server answer that have no record of their own. Tick it only if you mean that."
	importReplaces    = "The zone has other values here. Tick it to replace them."
	importOldServer   = "It points at the old server, so it stops working when that one is switched off."
	importFollows     = "In the file this name follows the domain, which was the old server and is this one now. Written with the old server's address, it stays there until you change it."
	importFollowsHere = "It follows the website's domain, so it leads to this server. If it belongs to the old server, add an A record with that server's address instead."
	importMX          = "In the file, mail goes to the domain's own address, which was the old server and is this one now. This server does not take the domain's mail. Written this way, mail still goes to the old server."
	importMXHere      = "It sends the domain's mail to this server, which does not take it. Add an A record such as mail with the old mail server's address first, then an MX record that names it."
	importMXName      = "The file does not have this one. The MX record needs a name that still leads to the old server."
	importMXHosted    = "This server takes the domain's mail, and the Email page writes the MX record for it. This one would send the mail elsewhere."
	importMXOwn       = "This server takes the domain's mail, and the Email page writes the MX record for it."
	importSPF         = "In the file, a and mx meant the old server, and they mean this one now. The old server's address is added, so it may still send the domain's mail."
	importSPFHere     = "Its a and mx meant the old server, and they mean this one now. Add ip4: and the old server's address after v=spf1 if that server still sends the domain's mail."
	importSPFHosted   = "This server sends the domain's mail, and the Email page keeps the SPF record for it. Add the senders you still use to that one instead."
	importDKIMHosted  = "This server signs the domain's mail with its own key at this name."
	importMailHosted  = "This server takes the domain's mail now. Tick it only if mail programs still have to reach the old server under this name."
)

// dnsImportFacts is what the plan needs to know besides the file.
type dnsImportFacts struct {
	domain   string
	zone     []hostaccounts.DNSRecordSet
	keep     hostaccounts.DNSKeep // with the website's aliases, the server's names in the zone and its address
	others   []string             // the names other accounts serve
	customer bool                 // a customer's change keeps to what is the customer's
	hosted   bool                 // this server takes the domain's mail
	mail     []hostaccounts.DNSRecordSet
}

// dnsImportSet is a record set as it would be written here.
type dnsImportSet struct {
	zonefile.Set
	file   []string // what the file has
	note   string
	untick bool
}

// dnsImporter makes the plan. sets is the file, with what was rewritten in
// place of what it had.
type dnsImporter struct {
	dnsImportFacts
	sets []dnsImportSet
	here []string // this server's address, and the one the website has in the zone
	old  []string // the addresses the domain has in the file, none of them here
}

func newDNSImporter(facts dnsImportFacts) *dnsImporter {
	p := &dnsImporter{dnsImportFacts: facts}
	if facts.keep.Address != "" {
		p.here = append(p.here, facts.keep.Address)
	}
	if set, ok := p.there("@", "A"); ok {
		p.here = append(p.here, set.Values...)
	}
	return p
}

// planDNSImport says of each of the file's sets what taking it would do, in
// the file's order.
func planDNSImport(file []zonefile.Set, facts dnsImportFacts) []WebsiteDNSImportRecord {
	p := newDNSImporter(facts)
	for _, set := range file {
		p.sets = append(p.sets, dnsImportSet{Set: set, file: set.Values})
	}
	p.old = p.oldAddresses(p.domain)
	p.keepFollowers()
	if !p.hosted {
		p.keepMail()
	}
	p.keepSenders()

	rows := make([]WebsiteDNSImportRecord, len(p.sets))
	var asked []int
	var changes []hostaccounts.DNSRecordSet
	for i, set := range p.sets {
		rows[i] = p.row(set)
		if len(rows[i].After) > 0 {
			asked = append(asked, i)
			changes = append(changes, rows[i].set())
		}
	}
	// What the host keeps, by the broker's own rule, asked for all at once.
	kept := hostaccounts.DNSKeptChanges(p.zone, p.domain, p.keep, changes)
	taken := make([]string, len(changes))
	if p.customer {
		taken = hostaccounts.DNSKeptChanges(p.zone, p.domain, hostaccounts.DNSKeep{Server: p.others}, changes)
	}
	for n, i := range asked {
		p.judge(&rows[i], kept[n], taken[n] != "" && kept[n] == "")
	}
	// A host the file does not have is wanted only for the MX record.
	for i, r := range rows {
		if len(r.File) == 0 && len(r.After) > 0 {
			rows[i].Take = r.Take && slices.ContainsFunc(rows, func(mx WebsiteDNSImportRecord) bool {
				return mx.Type == "MX" && mx.Take && slices.ContainsFunc(mx.After, func(v string) bool { return strings.HasSuffix(v, " "+r.Name+"."+p.domain) })
			})
		}
	}
	return rows
}

// set is the record set that taking the row writes.
func (r WebsiteDNSImportRecord) set() hostaccounts.DNSRecordSet {
	return hostaccounts.DNSRecordSet{Name: r.Name, Type: r.Type, TTL: r.TTL, Values: r.After}
}

func (r *WebsiteDNSImportRecord) leaveOut(why string) {
	r.State, r.After, r.Take, r.Note = "left_out", []string{}, false, why
}

// ---- Reading the file and the zone ----------------------------------------

func (p *dnsImporter) find(name, typ string) (dnsImportSet, bool) {
	i := slices.IndexFunc(p.sets, func(s dnsImportSet) bool { return !s.Outside && s.Name == name && s.Type == typ })
	if i < 0 {
		return dnsImportSet{}, false
	}
	return p.sets[i], true
}

func (p *dnsImporter) there(name, typ string) (hostaccounts.DNSRecordSet, bool) {
	i := slices.IndexFunc(p.zone, func(s hostaccounts.DNSRecordSet) bool { return strings.EqualFold(s.Name, name) && s.Type == typ })
	if i < 0 {
		return hostaccounts.DNSRecordSet{}, false
	}
	return p.zone[i], true
}

// inZone is host's name in the zone, false for a host outside the domain.
func (p *dnsImporter) inZone(host string) (string, bool) {
	if host == p.domain {
		return "@", true
	}
	return strings.CutSuffix(host, "."+p.domain)
}

// website says whether name is one the website itself answers at.
func (p *dnsImporter) website(name string) bool {
	return hostaccounts.DNSWebsiteAddress(p.domain, p.keep.Aliases, name, "A")
}

// maxCNAMEs bounds a chain of CNAMEs, which may lead in a circle.
const maxCNAMEs = 8

// oldAddresses are the IPv4 addresses the file gives host, nil when it has
// none or one of them is this server's.
func (p *dnsImporter) oldAddresses(host string) []string {
	for range maxCNAMEs {
		name, ok := p.inZone(host)
		if !ok {
			return nil
		}
		if a, ok := p.find(name, "A"); ok {
			for _, v := range a.Values {
				if ip, err := netip.ParseAddr(v); err != nil || !ip.Is4() || slices.Contains(p.here, v) {
					return nil
				}
			}
			return a.Values
		}
		c, ok := p.find(name, "CNAME")
		if !ok {
			return nil
		}
		host = c.Values[0]
	}
	return nil
}

// leadsHere says whether host will be this server once the file's records
// join the zone's: a name of the website, or one with its address.
func (p *dnsImporter) leadsHere(host string) bool {
	for range maxCNAMEs {
		name, ok := p.inZone(host)
		if !ok {
			return false
		}
		if p.website(name) {
			return true
		}
		// What the zone has comes first: it stays unless someone ticks
		// otherwise, and its CNAME keeps any address for that name out.
		if a, ok := p.there(name, "A"); ok {
			return p.anyHere(a.Values)
		}
		if c, ok := p.there(name, "CNAME"); ok {
			host = strings.ToLower(c.Values[0])
			continue
		}
		if a, ok := p.find(name, "A"); ok {
			return p.anyHere(a.Values)
		}
		c, ok := p.find(name, "CNAME")
		if !ok {
			return false
		}
		host = c.Values[0]
	}
	return false
}

// reaches says where mail for host arrives by the zone alone: whether host
// has an address, and whether that is this server's. A host outside the
// domain counts as having one elsewhere.
func (p *dnsImporter) reaches(host string) (address, here bool) {
	for range maxCNAMEs {
		name, ok := p.inZone(host)
		if !ok {
			return true, false
		}
		name = p.answering(name)
		if a, ok := p.there(name, "A"); ok {
			return true, p.website(name) || p.anyHere(a.Values)
		}
		if _, ok := p.there(name, "AAAA"); ok {
			return true, p.website(name)
		}
		c, ok := p.there(name, "CNAME")
		if !ok {
			return false, false
		}
		host = strings.ToLower(c.Values[0])
	}
	return false, false
}

// answering is the name whose records the zone answers name with: its own
// or, when nothing stands there, those of the wildcard above it.
func (p *dnsImporter) answering(name string) string {
	stands := func(name string) bool {
		return slices.ContainsFunc(p.zone, func(s hostaccounts.DNSRecordSet) bool {
			at := strings.ToLower(s.Name)
			return at == name || strings.HasSuffix(at, "."+name)
		})
	}
	up, more := name, true
	for !stands(up) {
		if _, up, more = strings.Cut(up, "."); !more {
			return "*"
		}
		if stands("*." + up) {
			return "*." + up
		}
	}
	return name
}

func (p *dnsImporter) anyHere(values []string) bool {
	return slices.ContainsFunc(values, func(v string) bool { return slices.Contains(p.here, v) })
}

// ---- What meant the old server --------------------------------------------

// keepFollowers gives a name that is a CNAME of the website's domain the
// old server's address in its place.
func (p *dnsImporter) keepFollowers() {
	for i, s := range p.sets {
		if s.Outside || s.Type != "CNAME" || len(s.Values) != 1 || p.website(s.Name) || p.shared(s.Name) {
			continue
		}
		name, ok := p.inZone(s.Values[0])
		if !ok || !p.website(name) {
			continue
		}
		if old := p.oldAddresses(s.Values[0]); old != nil {
			p.sets[i].Type, p.sets[i].Values = "A", old
			p.sets[i].file, p.sets[i].note = []string{"CNAME " + s.Values[0]}, importFollows
		}
	}
}

// shared says whether the file has a CNAME and another record at name.
func (p *dnsImporter) shared(name string) bool {
	return slices.ContainsFunc(p.sets, func(s dnsImportSet) bool { return !s.Outside && s.Name == name && s.Type != "CNAME" })
}

// keepMail makes an MX record that names the website's domain name a host
// that still leads to the old server, and adds that host when the file has
// none.
func (p *dnsImporter) keepMail() {
	for i := range p.sets {
		s := p.sets[i]
		if s.Outside || s.Type != "MX" {
			continue
		}
		values, note := slices.Clone(s.Values), ""
		for n, v := range values {
			priority, host, _ := strings.Cut(v, " ")
			if !p.leadsHere(host) {
				continue
			}
			note = importMXHere
			name := p.mailName(p.oldAddresses(host))
			if name == "" {
				p.sets[i].untick = true
				break
			}
			values[n] = priority + " " + name + "." + p.domain
			note = importMX
		}
		if p.sets[i].note = note; note == importMX {
			slices.Sort(values)
			p.sets[i].Values = slices.Compact(values)
		}
	}
}

// mailName is a name for the old mail server at the addresses old: one the
// file or the zone has there already, or a free one, which joins the sets.
func (p *dnsImporter) mailName(old []string) string {
	if old == nil {
		return ""
	}
	for _, name := range []string{"mail", "oldmail"} {
		if _, ok := p.there(name, "CNAME"); ok {
			continue // it leads where the zone says, whatever the file has
		}
		if a, ok := p.there(name, "A"); ok {
			if sameValues("A", a.Values, old) {
				return name
			}
			continue
		}
		if a, ok := p.find(name, "A"); ok {
			if sameValues("A", a.Values, old) {
				return name
			}
			continue
		}
		full := name + "." + p.domain
		if p.website(name) || hostaccounts.DNSNameOfOther(name, p.domain, p.others) ||
			slices.ContainsFunc(p.keep.Server, func(n string) bool { return n == full || strings.HasSuffix(full, "."+n) }) {
			continue
		}
		if _, ok := p.find(name, "CNAME"); ok {
			continue
		}
		p.sets = append(p.sets, dnsImportSet{Set: zonefile.Set{Name: name, Type: "A", TTL: emailDefaultTTL, Values: old}, note: importMXName})
		return name
	}
	return ""
}

// keepSenders adds the old server's address to an SPF record whose a or mx
// allowed it through the domain's own name. Where this server sends the
// domain's mail, the file's SPF record is left out, unless the zone has the
// very same, and other texts stay.
func (p *dnsImporter) keepSenders() {
	texts, _ := p.there("@", "TXT")
	other := func(v string) bool { return isSPF(v) && !slices.Contains(texts.Values, v) }
	for i := range p.sets {
		s := p.sets[i]
		if s.Outside || s.Type != "TXT" {
			continue
		}
		if p.hosted && s.Name == "@" && slices.ContainsFunc(s.Values, isSPF) {
			if slices.ContainsFunc(s.Values, other) {
				p.sets[i].Values, p.sets[i].note = slices.DeleteFunc(slices.Clone(s.Values), other), importSPFHosted
			}
			continue
		}
		for n, value := range s.Values {
			terms, ok := spfTerms(value)
			if !ok {
				continue
			}
			old, unknown := p.sendersMeant(terms[:spfAll(terms)], s.Name)
			switch {
			case len(old) > 0:
				values := slices.Clone(p.sets[i].Values)
				values[n] = strings.Join(slices.Concat([]string{"v=spf1"}, old, terms), " ")
				p.sets[i].Values, p.sets[i].note = values, importSPF
			case unknown:
				p.sets[i].untick, p.sets[i].note = true, importSPFHere
			}
		}
	}
}

// sendersMeant are the ip4 terms for the old server that an SPF record at
// name allowed by an a or mx term and names nowhere. unknown is true when
// such a term means this server now and the file does not say which it was.
func (p *dnsImporter) sendersMeant(terms []string, name string) (old []string, unknown bool) {
	allowed := func(term string) bool {
		return slices.ContainsFunc(terms, func(t string) bool { m, q := spfMechanism(t); return q == '+' && (m == term || m == term+"/32") })
	}
	add := func(host string) {
		if inside, ok := p.inZone(host); !ok || !p.website(inside) {
			return
		}
		addresses := p.oldAddresses(host)
		if addresses == nil {
			unknown = unknown || !p.fileSaysHere(host)
		}
		for _, a := range addresses {
			if term := "ip4:" + a; !allowed(term) && !slices.Contains(old, term) {
				old = append(old, term)
			}
		}
	}
	own := p.domain
	if name != "@" {
		own = name + "." + p.domain
	}
	for _, t := range terms {
		m, q := spfMechanism(t)
		m, _, _ = strings.Cut(m, "/")
		kind, host, named := strings.Cut(m, ":")
		if !named {
			host = own
		}
		switch host = strings.TrimSuffix(host, "."); {
		case q != '+':
		case kind == "a":
			add(host)
		case kind == "mx":
			inside, ok := p.inZone(host)
			mx, found := p.find(inside, "MX")
			if !ok || !found {
				continue
			}
			// As the file has it: keepMail may have written another host.
			for _, v := range mx.file {
				_, host, _ := strings.Cut(v, " ")
				add(host)
			}
		}
	}
	return old, unknown && len(old) == 0
}

// fileSaysHere says whether the file itself gives host this server's
// address, so that nothing in it meant another server.
func (p *dnsImporter) fileSaysHere(host string) bool {
	for range maxCNAMEs {
		name, ok := p.inZone(host)
		if !ok {
			return false
		}
		if a, ok := p.find(name, "A"); ok {
			return p.anyHere(a.Values)
		}
		c, ok := p.find(name, "CNAME")
		if !ok {
			return false
		}
		host = c.Values[0]
	}
	return false
}

// ---- One row --------------------------------------------------------------

// row is what taking set would do, before what the host keeps is asked.
func (p *dnsImporter) row(set dnsImportSet) WebsiteDNSImportRecord {
	if len(set.Values) == 0 {
		set.Values = set.file
		set.untick = true
	}
	r := WebsiteDNSImportRecord{Name: set.Name, Outside: set.Outside, Type: set.Type, TTL: set.TTL, State: "new", File: append([]string{}, set.file...), Current: []string{}, After: []string{}, Note: set.note}
	if why := p.refused(set); why != "" {
		r.leaveOut(why)
		return r
	}
	r.TTL = hostaccounts.DNSTTL(set.TTL)
	there, ok := p.there(set.Name, set.Type)
	if ok {
		r.Current = slices.Clone(there.Values)
		r.TTL = there.TTL
	}
	after, lost := set.Values, true
	if set.Type == "TXT" {
		after, lost = joinTexts(set.Name, r.Current, set.Values)
	}
	switch {
	case ok && sameValues(set.Type, there.Values, after):
		// Nothing is written, but the file's SPF record is still not here.
		if r.State = "same"; r.Note != importSPFHosted {
			r.Note = ""
		}
		return r
	case p.conflicts(set) != "":
		r.leaveOut(p.conflicts(set))
		return r
	case ok && lost:
		r.State, r.TTL = "replaces", hostaccounts.DNSTTL(set.TTL)
	case ok:
		r.State = "adds"
	}
	if err := hostaccounts.CheckDNSRecordSet(p.domain, hostaccounts.DNSRecordSet{Name: set.Name, Type: set.Type, TTL: r.TTL, Values: after}); err != nil {
		r.leaveOut(importTooLarge)
		return r
	}
	r.After, r.Take = slices.Clone(after), !set.untick
	return r
}

// refused says why set can be written into no zone, or not into this one
// whatever it holds.
func (p *dnsImporter) refused(set dnsImportSet) string {
	twice := func(name string) bool { return name == p.domain || strings.HasSuffix(name, "."+p.domain) }
	switch {
	case set.Outside:
		return importOutside
	case set.Type == "SOA":
		return importSOA
	case set.Type == "NS" && set.Name == "@":
		return importNS
	case set.Type == "NS":
		return importNSBelow
	case set.Type == "SRV" && slices.ContainsFunc(set.Values, cpanelService):
		return importCPanelSRV
	case !hostaccounts.DNSTypeHosted(set.Type):
		return importNoType
	case twice(set.Name):
		return importDot
	}
	if set.Type == "CNAME" && p.shared(set.Name) {
		return importCNAMEFile
	}
	for _, v := range set.Values {
		host := v
		if set.Type == "MX" {
			_, host, _ = strings.Cut(v, " ")
		}
		if inside, ok := strings.CutSuffix(host, "."+p.domain); (set.Type == "MX" || set.Type == "CNAME") && ok && twice(inside) {
			return importDot
		}
		if set.Type == "MX" && host == "." {
			return importNoMail
		}
	}
	checked := hostaccounts.DNSRecordSet{Name: set.Name, Type: set.Type, TTL: hostaccounts.DNSTTL(set.TTL), Values: set.Values}
	switch err := hostaccounts.CheckDNSRecordSet(p.domain, checked); {
	case set.Broken:
		return importValue
	case errors.Is(err, hostaccounts.ErrDNSRecordName):
		return importName
	case errors.Is(err, hostaccounts.ErrDNSSetTooLarge):
		return importTooLarge
	case err != nil && set.Type == "TXT":
		return importText
	case err != nil:
		return importValue
	case hostaccounts.DNSNameOfOther(set.Name, p.domain, p.others):
		return importNameTaken
	}
	return ""
}

// conflicts says why the records at set's name in the zone keep it out: a
// CNAME is alone at its name.
func (p *dnsImporter) conflicts(set dnsImportSet) string {
	if p.website(set.Name) && set.Type == "CNAME" {
		return importWebsite
	}
	for _, s := range p.zone {
		if !strings.EqualFold(s.Name, set.Name) || s.Type == set.Type {
			continue
		}
		if s.Type == "CNAME" {
			return importCNAMEThere
		}
		if set.Type == "CNAME" {
			return importOthersThere
		}
	}
	return ""
}

// judge settles a row that could be written: what the host keeps, and what
// is not ticked at first.
func (p *dnsImporter) judge(r *WebsiteDNSImportRecord, kept string, taken bool) {
	untick := func(why string) { r.Take, r.Note = false, why }
	switch {
	case kept == hostaccounts.DNSKeptWebsite && r.Type == "AAAA":
		r.leaveOut(importWebsiteSix)
	case kept == hostaccounts.DNSKeptWebsite:
		r.leaveOut(importWebsite)
	case p.customer && kept == hostaccounts.DNSKeptServer:
		r.leaveOut(importKept)
	case p.customer && kept == hostaccounts.DNSKeptAnswer:
		r.leaveOut(importKeptAnswer)
	case taken:
		r.leaveOut(importNameTaken)
	case p.hosted && strings.Contains(r.Name+".", "._domainkey.") && slices.ContainsFunc(p.mail, func(m hostaccounts.DNSRecordSet) bool { return m.Name == r.Name && m.Type == r.Type }):
		r.leaveOut(importDKIMHosted)
	case kept == hostaccounts.DNSKeptServer:
		untick(importServer)
	case kept == hostaccounts.DNSKeptAnswer:
		untick(importAnswer)
	case p.hosted && r.Name == "@" && r.Type == "MX" && slices.ContainsFunc(r.After, func(v string) bool { _, host, _ := strings.Cut(v, " "); return p.leadsHere(host) }):
		r.leaveOut(importMXOwn)
	case p.hosted && r.Name == "@" && r.Type == "MX":
		untick(importMXHosted)
	case p.cpanelName(*r):
		untick(importCPanel)
	case r.Type == "TXT" && (firstLabel(r.Name) == "_acme-challenge" || firstLabel(r.Name) == "_cpanel-dcv-test-record"):
		untick(importProof)
	case p.hosted && slices.Contains([]string{"mail", "imap", "pop", "smtp"}, firstLabel(r.Name)) && r.Type != "TXT" && (p.atOld(r.After) || p.followsHere(*r)):
		untick(importMailHosted)
	case p.followsHere(*r) && !p.fileSaysHere(r.After[0]):
		untick(importFollowsHere)
	case r.State == "replaces":
		// The reason a rewritten record is as it is says more.
		if r.Take = false; r.Note == "" {
			r.Note = importReplaces
		}
	case r.Note == "" && r.Type == "A" && p.atOld(r.After):
		r.Note = importOldServer
	}
}

func isSPF(value string) bool { _, ok := spfTerms(value); return ok }

func firstLabel(name string) string {
	label, _, _ := strings.Cut(name, ".")
	return label
}

func (p *dnsImporter) atOld(values []string) bool {
	return slices.ContainsFunc(values, func(v string) bool { return slices.Contains(p.old, v) })
}

func (p *dnsImporter) followsHere(r WebsiteDNSImportRecord) bool {
	return r.Type == "CNAME" && len(r.After) == 1 && p.leadsHere(r.After[0])
}

// cpanelName says whether a row is a name cPanel makes for its own pages
// and services. Those other hosts use too, such as autodiscover, count only
// while they lead to the old server or here.
func (p *dnsImporter) cpanelName(r WebsiteDNSImportRecord) bool {
	switch label := firstLabel(r.Name); label {
	case "cpanel", "whm", "webdisk", "cpcalendars", "cpcontacts":
		return r.Type != "TXT"
	case "webmail", "ftp", "autoconfig", "autodiscover":
		return p.atOld(r.After) || p.followsHere(r)
	case "_caldav", "_caldavs", "_carddav", "_carddavs":
		return r.Type == "TXT" // the path of a service whose SRV record is left out
	}
	return false
}

// cpanelService says whether an SRV value names cPanel's service: its
// calendar ports, or its mail program help.
func cpanelService(value string) bool {
	f := strings.Fields(value)
	return len(f) == 4 && (f[2] == "2079" || f[2] == "2080" || strings.HasSuffix(strings.ToLower(f[3]), ".cpanel.net."))
}

// joinTexts adds the file's texts to those at name. Of an SPF record, a
// DMARC record and a DKIM key a name holds one, so the file's takes the
// place of the one there; lost says so.
func joinTexts(name string, there, file []string) (after []string, lost bool) {
	kind := func(v string) string {
		switch {
		case isSPF(v):
			return "spf"
		case isDMARC(v):
			return "dmarc"
		case strings.Contains(name+".", "._domainkey."):
			return "dkim"
		}
		return ""
	}
	after = slices.Clone(there)
	for _, v := range file {
		if slices.Contains(after, v) {
			continue
		}
		i := slices.IndexFunc(there, func(t string) bool { return kind(v) != "" && kind(t) == kind(v) })
		if i >= 0 && after[i] == there[i] {
			after[i], lost = v, true
		} else {
			after = append(after, v)
		}
	}
	return after, lost
}

// sameValues says whether two sets of typ hold the same, in any order.
func sameValues(typ string, a, b []string) bool {
	plain := func(values []string) []string {
		out := slices.Clone(values)
		if typ != "TXT" {
			for i := range out {
				out[i] = strings.ToLower(out[i])
			}
		}
		slices.Sort(out)
		return out
	}
	return slices.Equal(plain(a), plain(b))
}
