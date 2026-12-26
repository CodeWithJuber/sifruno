package hostaccounts

import (
	"context"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"sifruno/internal/cpsource"
)

// Where the mail of the domain's other addresses goes on the old server: its
// forwarders, its default address, and what this server has nothing like. A
// look at the mailboxes (mailmove.go) reads it too and says of each forwarder
// whether the same can be made here. It makes none: whoever looked makes them
// as any other (setForwarder, setCatchAll), with the checks of these.
//
// The addresses are those of other people. They are in the answer and nowhere
// else: not in an error, a log or a journal. Of a program or a path on the old
// server only that there is one is told, since a command can hold a secret
// (cpsource.Forward).

const (
	// mailForwardsTimeout bounds all that a look reads for this. It comes on
	// top of mailMoveSourceTimeout, so that a list that hangs takes nothing
	// from the mailboxes.
	mailForwardsTimeout = 30 * time.Second
	// maxOldName bounds an address's part before the @ as the old server
	// writes it.
	maxOldName = 254
)

// The Status of a forwarder or the default address of the old server.
const (
	OldForwardFree    = "free"          // the same can be made here
	OldForwardHere    = "here"          // the same is here
	OldForwardOther   = "other"         // here it leads elsewhere
	OldForwardMailbox = "mailbox"       // the address is a mailbox there too, which comes along without its forwarding
	OldForwardTaken   = "taken"         // the address is a mailbox here, and was none there
	OldForwardNeeds   = "needs_mailbox" // it leads to an address of the domain that is no mailbox here
	OldForwardStays   = "stays"         // it cannot come along, for the reason Why
	OldForwardNone    = "none"          // a default address that refuses mail, as it is here without a catch-all
)

// Why a forwarder or a default address cannot come along, besides the kinds
// of cpsource.Forward: this server gives no address that name; a circle of
// forwarders; a default address that is no mailbox of the domain; one that is
// out of use, because the mail goes to another domain
// (OldForwarding.DomainTo). OldForwardMany is also said of what cpsource read
// whole and leads to more than maxForwardTo addresses.
const (
	OldForwardName    = "name"
	OldForwardCircle  = "circle"
	OldForwardMany    = cpsource.ForwardMany
	OldForwardAddress = "address"
	OldForwardDomain  = "domain"
)

var oldForwardWhys = []string{cpsource.ForwardProgram, cpsource.ForwardFile, cpsource.ForwardUser, cpsource.ForwardFail, cpsource.ForwardBlackhole, cpsource.ForwardDefer, cpsource.ForwardInclude, cpsource.ForwardUnknown,
	OldForwardName, OldForwardCircle, OldForwardMany, OldForwardAddress, OldForwardDomain}

// OldForwarder is one address of the domain that passes its mail on. To are
// the addresses the mail reaches in the end: another forwarder of the domain
// among them is replaced by its own, since a forwarder here never leads to a
// forwarder. There are at most maxForwardTo; with Why they are only some. Why
// is set whatever the Status, also of one that has been made here by hand.
type OldForwarder struct {
	Name   string   `json:"name"`
	Status string   `json:"status"`
	To     []string `json:"to"`
	Why    string   `json:"why,omitempty"`
}

// OldDefault is where mail to addresses that do not exist goes. Name is the
// mailbox of the domain that gets it, which can be the catch-all here; To are
// the addresses when they are not that.
type OldDefault struct {
	Status string   `json:"status"`
	Name   string   `json:"name,omitempty"`
	To     []string `json:"to"`
	Why    string   `json:"why,omitempty"`
}

// The parts of OldForwarding, as Unread names them.
const (
	OldPartForwarders     = "forwarders"
	OldPartDefault        = "default"
	OldPartDomain         = "domain"
	OldPartAutoresponders = "autoresponders"
	OldPartLists          = "lists"
)

// OldForwarding is all of it. Unread are the parts the old server did not
// show: whether there are any is not known then, and Default is nil when it is
// one of them. DomainTo is the domain that mail to addresses that do not exist
// goes to instead of the default address. Neither that nor the addresses that
// answer by themselves (Autoresponders) nor the mailing lists (Lists) come
// along.
type OldForwarding struct {
	Unread         []string       `json:"unread"`
	Forwarders     []OldForwarder `json:"forwarders"`
	Default        *OldDefault    `json:"default,omitempty"`
	DomainTo       string         `json:"domain_to,omitempty"`
	Autoresponders []string       `json:"autoresponders"`
	Lists          []string       `json:"lists"`
}

func badOldName(name string) bool {
	return name == "" || len(name) > maxOldName || !utf8.ValidString(name) || slices.ContainsFunc([]rune(name), unicode.IsControl)
}

func badOldTo(to []string) bool {
	return to == nil || len(to) > maxForwardTo || slices.ContainsFunc(to, func(address string) bool { return !validForwardAddress(address) })
}

func badOldWhy(why string) bool { return why != "" && !slices.Contains(oldForwardWhys, why) }

func (f OldForwarder) valid() bool {
	switch f.Status {
	case OldForwardFree, OldForwardHere, OldForwardNeeds:
		return f.Why == "" && validForwarder(f.Name, f.To)
	case OldForwardStays, OldForwardOther, OldForwardMailbox, OldForwardTaken:
		return !badOldName(f.Name) && !badOldTo(f.To) && !badOldWhy(f.Why) && (f.Status != OldForwardStays || f.Why != "")
	}
	return false
}

func (d OldDefault) valid() bool {
	if badOldTo(d.To) || badOldWhy(d.Why) || d.Name != "" && !validMailboxName(d.Name) {
		return false
	}
	switch d.Status {
	case OldForwardFree, OldForwardHere, OldForwardNeeds:
		return d.Name != "" && d.Why == ""
	case OldForwardStays:
		return d.Why != ""
	case OldForwardOther, OldForwardNone:
		return true
	}
	return false
}

// valid takes nil: a broker older than this says nothing of it.
func (o *OldForwarding) valid() bool {
	if o == nil {
		return true
	}
	parts := []string{OldPartForwarders, OldPartDefault, OldPartDomain, OldPartAutoresponders, OldPartLists}
	return o.Unread != nil && o.Forwarders != nil && o.Autoresponders != nil && o.Lists != nil &&
		!slices.ContainsFunc(o.Unread, func(part string) bool { return !slices.Contains(parts, part) }) &&
		(o.Default == nil) == slices.Contains(o.Unread, OldPartDefault) && (o.Default == nil || o.Default.valid()) &&
		(o.DomainTo == "" || validDomain(o.DomainTo)) && !slices.ContainsFunc(o.Autoresponders, badOldName) && !slices.ContainsFunc(o.Lists, badOldName) &&
		!slices.ContainsFunc(o.Forwarders, func(f OldForwarder) bool { return !f.valid() })
}

// fit makes each part unread that valid would refuse, so that nothing the old
// server says of its forwarders can take the look at the mailboxes with it.
func (o *OldForwarding) fit() *OldForwarding {
	drop := func(part string) {
		if !slices.Contains(o.Unread, part) {
			o.Unread = append(o.Unread, part)
		}
	}
	if slices.ContainsFunc(o.Forwarders, func(f OldForwarder) bool { return !f.valid() }) {
		o.Forwarders = []OldForwarder{}
		drop(OldPartForwarders)
	}
	if o.DomainTo != "" && !validDomain(o.DomainTo) {
		// The default address was judged by it.
		o.DomainTo, o.Default = "", nil
		drop(OldPartDomain)
	}
	if o.Default == nil || !o.Default.valid() {
		o.Default = nil
		drop(OldPartDefault)
	}
	if slices.ContainsFunc(o.Autoresponders, badOldName) {
		o.Autoresponders = []string{}
		drop(OldPartAutoresponders)
	}
	if slices.ContainsFunc(o.Lists, badOldName) {
		o.Lists = []string{}
		drop(OldPartLists)
	}
	return o
}

// oldForwards is what the old server says of it, unchecked.
type oldForwards struct {
	unread               []string
	forwarders           []cpsource.Forward
	catchAll             cpsource.Forward
	domainTo             string
	autoresponders, list []string
}

// readOldForwards asks the old server, with one command for each part. A part
// that cannot be read is unread and no error: the look at the mailboxes stands
// without it. Once the server cannot be reached it is not asked again.
func (s *store) readOldForwards(ctx context.Context, m migrationRecord, answers *CPanelAnswers, user, domain string) oldForwards {
	ctx, cancel := context.WithTimeout(ctx, mailForwardsTimeout)
	defer cancel()
	out, reached := oldForwards{unread: []string{}}, true
	read := func(part string, command func(user, domain string) (string, error), parse func(raw []byte) error) {
		line, err := command(user, domain)
		if err == nil && reached {
			raw, ok, err := s.oldForwardAnswer(ctx, m, answers, part, line)
			if ok && parse(raw) == nil {
				return
			}
			reached = err == nil
		}
		out.unread = append(out.unread, part)
	}
	read(OldPartForwarders, cpsource.ForwardersCommand, func(raw []byte) (err error) {
		out.forwarders, err = cpsource.ParseForwarders(raw, domain)
		return err
	})
	read(OldPartDefault, cpsource.DefaultAddressCommand, func(raw []byte) (err error) {
		out.catchAll, err = cpsource.ParseDefaultAddress(raw, domain)
		return err
	})
	read(OldPartDomain, cpsource.DomainForwarderCommand, func(raw []byte) (err error) {
		out.domainTo, err = cpsource.ParseDomainForwarder(raw, domain)
		return err
	})
	read(OldPartAutoresponders, cpsource.AutorespondersCommand, func(raw []byte) (err error) {
		out.autoresponders, err = cpsource.ParseAutoresponders(raw, domain)
		return err
	})
	read(OldPartLists, cpsource.MailingListsCommand, func(raw []byte) (err error) {
		out.list, err = cpsource.ParseMailingLists(raw, domain)
		return err
	})
	return out
}

// oldAddresses are the domain's addresses on the old server: its mailboxes,
// and those that pass their mail on. One name can be both, and then "both
// will receive mail" (https://docs.cpanel.net/cpanel/email/forwarders/).
type oldAddresses struct {
	domain   string
	boxes    map[string]bool
	forwards map[string]cpsource.Forward
}

// name is which of them an address of the domain is, "" for another domain's.
// Mail to info+shop@ goes to info@, unless the old server forwards the whole
// name.
func (o oldAddresses) name(address string) string {
	if name, ok := strings.CutSuffix(address, "@"+o.domain); ok {
		if _, ok = o.forwards[name]; ok {
			return name
		}
	}
	return emailLocal(address, o.domain)
}

// oldEnds is where the mail to a forwarding name ends up. to are the
// addresses, sorted, each once, and no more than the first maxForwardTo and
// one: that is enough to know the first ones of whatever leads there. why is
// the first reason why the same cannot be made here, "" when it can.
type oldEnds struct {
	to  []string
	why string
}

func (e *oldEnds) stop(why string) {
	if e.why == "" {
		e.why = why
	}
}

func firstEnds(to []string) []string {
	slices.Sort(to)
	to = slices.Compact(to)
	return to[:min(len(to), maxForwardTo+1)]
}

// ends follows every forwarding name to its end, each once: what others lead
// to is known when they are followed, so the time grows with the destinations
// alone. The names of a circle all reach the same, and are done together when
// the first of them is (Tarjan's strongly connected components). It ends early
// with ctx, and is then not complete.
func (o oldAddresses) ends(ctx context.Context) map[string]oldEnds {
	done, own := map[string]oldEnds{}, map[string]oldEnds{}
	// The names that are not done, in the order they were met; the number of
	// each in it, and the lowest number that it leads back to.
	open, at, low := []string{}, map[string]int{}, map[string]int{}
	var follow func(name string)
	follow = func(name string) {
		at[name] = len(at) + 1
		low[name], open = at[name], append(open, name)
		e := oldEnds{why: o.forwards[name].Kind}
		for _, address := range o.forwards[name].To {
			next := o.name(address)
			_, forwards := o.forwards[next]
			switch {
			case !validForwardAddress(address):
				e.stop(cpsource.ForwardUnknown)
			case next == name && o.boxes[name]:
				// Its own mailbox, which the mail reaches anyway.
			case next != "" && forwards:
				if box := next + "@" + o.domain; o.boxes[next] && validForwardAddress(box) {
					e.to = append(e.to, box)
				} else if o.boxes[next] {
					e.stop(cpsource.ForwardUnknown)
				}
				if at[next] == 0 && ctx.Err() == nil {
					follow(next)
				}
				if end, ok := done[next]; ok {
					e.to = append(e.to, end.to...)
					e.stop(end.why)
				} else {
					low[name] = min(low[name], low[next])
					e.stop(OldForwardCircle)
				}
			case next != "" && !validMailboxName(next), next == "" && strings.HasSuffix(address, "@"+o.domain):
				// An address of the domain that no mailbox here can have.
				e.stop(cpsource.ForwardUnknown)
			default:
				e.to = append(e.to, address)
			}
		}
		e.to = firstEnds(e.to)
		if own[name] = e; low[name] < at[name] {
			return
		}
		from := slices.Index(open, name)
		circle, to := open[from:], []string{}
		for _, one := range circle {
			to = append(to, own[one].to...)
		}
		to = firstEnds(to)
		for _, one := range circle {
			done[one] = oldEnds{to, own[one].why}
		}
		open = open[:from]
	}
	for name := range o.forwards {
		if at[name] == 0 && ctx.Err() == nil {
			follow(name)
		}
	}
	return done
}

// oldForwarding says of each address what could be made of it here, where m
// is what this server has now.
func oldForwarding(ctx context.Context, domain string, boxes []cpsource.Mailbox, read oldForwards, m mailState) *OldForwarding {
	old := oldAddresses{domain, map[string]bool{}, map[string]cpsource.Forward{}}
	for _, b := range boxes {
		old.boxes[strings.ToLower(b.Name)] = true
	}
	for _, f := range read.forwarders {
		old.forwards[f.Name] = f
	}
	lists := map[string]stalwartList{}
	for _, l := range m.lists {
		if l.DomainID == m.domain.ID {
			lists[l.Name] = l
		}
	}
	out := &OldForwarding{Unread: read.unread, Forwarders: []OldForwarder{}, DomainTo: read.domainTo, Autoresponders: append([]string{}, read.autoresponders...), Lists: append([]string{}, read.list...)}
	ends := old.ends(ctx)
	if ctx.Err() != nil && !slices.Contains(out.Unread, OldPartForwarders) {
		// Nobody waits for it any more, or it was not followed to its end.
		out.Unread, read.forwarders = append(out.Unread, OldPartForwarders), nil
	}
	for _, forward := range read.forwarders {
		end := ends[forward.Name]
		if len(end.to) > maxForwardTo {
			end.stop(OldForwardMany)
		}
		if !validMailboxName(forward.Name) {
			end.stop(OldForwardName)
		}
		f := OldForwarder{Name: forward.Name, Status: OldForwardFree, To: append([]string{}, end.to[:min(len(end.to), maxForwardTo)]...), Why: end.why}
		list, here := lists[f.Name]
		switch {
		case old.boxes[f.Name] && len(f.To) == 0 && f.Why == "":
			// It leads to its own mailbox alone.
			continue
		case here && f.Why == "" && sameAddresses(list.To, f.To):
			f.Status = OldForwardHere
		case here:
			f.Status = OldForwardOther
		case old.boxes[f.Name]:
			f.Status = OldForwardMailbox
		case m.hasAccount(f.Name):
			f.Status = OldForwardTaken
		case f.Why != "":
			f.Status = OldForwardStays
		case slices.ContainsFunc(f.To, func(address string) bool {
			return strings.HasSuffix(address, "@"+domain) && !m.hasAccount(emailLocal(address, domain))
		}):
			f.Status = OldForwardNeeds
		}
		out.Forwarders = append(out.Forwarders, f)
	}
	if !slices.Contains(read.unread, OldPartDefault) {
		out.Default = old.fallback(read, m)
	}
	return out.fit()
}

// fallback is the default address. The old server's own words for a domain
// forwarder: it "overrides the default address settings".
func (o oldAddresses) fallback(read oldForwards, m mailState) *OldDefault {
	d := OldDefault{To: []string{}, Why: read.catchAll.Kind}
	for _, address := range read.catchAll.To {
		if !validForwardAddress(address) {
			d.Why = cpsource.ForwardUnknown
		} else if len(d.To) < maxForwardTo {
			d.To = append(d.To, address)
		}
	}
	if len(d.To) == 1 && d.Why == "" {
		name, _ := strings.CutSuffix(d.To[0], "@"+o.domain)
		if _, forwards := o.forwards[name]; validMailboxName(name) && (o.boxes[name] || !forwards) {
			d.Name, d.To = name, []string{}
		}
	}
	switch {
	case d.Why == cpsource.ForwardFail && len(d.To) == 0:
		return &OldDefault{Status: OldForwardNone, To: []string{}}
	case read.domainTo != "":
		d.Why = OldForwardDomain
	case d.Why == "" && d.Name == "":
		d.Why = OldForwardAddress
	}
	switch {
	case d.Why == "" && m.domain.CatchAll == d.Name+"@"+o.domain:
		d.Status = OldForwardHere
	case m.domain.CatchAll != "":
		d.Status = OldForwardOther
	case d.Why != "":
		d.Status = OldForwardStays
	case !slices.ContainsFunc(m.boxes, func(a stalwartAccount) bool { return a.Name == d.Name }):
		d.Status = OldForwardNeeds
	default:
		d.Status = OldForwardFree
	}
	return &d
}

func sameAddresses(a, b []string) bool {
	a, b = slices.Clone(a), slices.Clone(b)
	slices.Sort(a)
	slices.Sort(b)
	return slices.Equal(a, b)
}
