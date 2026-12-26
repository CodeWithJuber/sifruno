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
	OldForwardNone    = "none"          // a default address that refuses mail, or none: as it is here without a catch-all
)

// Why a forwarder or a default address cannot come along, besides the kinds
// of cpsource.Forward: this server gives no address that name; a circle of
// forwarders; more than maxForwardTo addresses; a default address that is no
// mailbox of the domain; one that is out of use, because the mail goes to
// another domain (OldForwarding.DomainTo).
const (
	OldForwardName    = "name"
	OldForwardCircle  = "circle"
	OldForwardMany    = "many"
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

// valid takes nil: a broker older than this says nothing of it.
func (o *OldForwarding) valid() bool {
	if o == nil {
		return true
	}
	parts := []string{OldPartForwarders, OldPartDefault, OldPartDomain, OldPartAutoresponders, OldPartLists}
	badName := func(name string) bool {
		return name == "" || len(name) > maxOldName || !utf8.ValidString(name) || slices.ContainsFunc([]rune(name), unicode.IsControl)
	}
	badTo := func(to []string) bool {
		return to == nil || len(to) > maxForwardTo || slices.ContainsFunc(to, func(address string) bool { return !validForwardAddress(address) })
	}
	badWhy := func(why string) bool { return why != "" && !slices.Contains(oldForwardWhys, why) }
	if o.Unread == nil || o.Forwarders == nil || o.Autoresponders == nil || o.Lists == nil ||
		slices.ContainsFunc(o.Unread, func(part string) bool { return !slices.Contains(parts, part) }) ||
		(o.Default == nil) != slices.Contains(o.Unread, OldPartDefault) ||
		o.DomainTo != "" && !validDomain(o.DomainTo) || slices.ContainsFunc(o.Autoresponders, badName) || slices.ContainsFunc(o.Lists, badName) {
		return false
	}
	if d := o.Default; d != nil {
		switch {
		case badTo(d.To) || badWhy(d.Why) || d.Name != "" && !validMailboxName(d.Name):
			return false
		case d.Status == OldForwardFree || d.Status == OldForwardHere || d.Status == OldForwardNeeds:
			if d.Name == "" || d.Why != "" {
				return false
			}
		case d.Status == OldForwardStays:
			if d.Why == "" {
				return false
			}
		case d.Status != OldForwardOther && d.Status != OldForwardNone:
			return false
		}
	}
	return !slices.ContainsFunc(o.Forwarders, func(f OldForwarder) bool {
		switch f.Status {
		case OldForwardFree, OldForwardHere, OldForwardNeeds:
			return f.Why != "" || !validForwarder(f.Name, f.To)
		case OldForwardStays:
			return f.Why == "" || badName(f.Name) || badTo(f.To) || badWhy(f.Why)
		case OldForwardOther, OldForwardMailbox, OldForwardTaken:
			return badName(f.Name) || badTo(f.To) || badWhy(f.Why)
		}
		return true
	})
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
func (s *store) readOldForwards(ctx context.Context, m migrationRecord, user, domain string) oldForwards {
	ctx, cancel := context.WithTimeout(ctx, mailForwardsTimeout)
	defer cancel()
	out, reached := oldForwards{unread: []string{}}, true
	read := func(part string, command func(user, domain string) (string, error), parse func(raw []byte) error) {
		line, err := command(user, domain)
		if err == nil && reached {
			raw, ok, err := s.oldMailFile(ctx, m, line)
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

// ends are the addresses the mail to a forwarding name reaches in the end,
// sorted, and why the same cannot be made here, "" when it can.
func (o oldAddresses) ends(name string) (to []string, why string) {
	const under, done = 1, 2
	seen := map[string]int{}
	stop := func(reason string) {
		if why == "" {
			why = reason
		}
	}
	var follow func(name string)
	follow = func(name string) {
		seen[name] = under
		if kind := o.forwards[name].Kind; kind != "" {
			stop(kind)
		}
		for _, address := range o.forwards[name].To {
			next := o.name(address)
			_, forwards := o.forwards[next]
			switch {
			case !validForwardAddress(address):
				stop(cpsource.ForwardUnknown)
			case next == name && o.boxes[name]:
				// Its own mailbox, which the mail reaches anyway.
			case next != "" && forwards:
				if o.boxes[next] {
					to = append(to, next+"@"+o.domain)
				}
				if seen[next] == under {
					stop(OldForwardCircle)
				} else if seen[next] != done {
					follow(next)
				}
			case next != "" && !validMailboxName(next), next == "" && strings.HasSuffix(address, "@"+o.domain):
				// An address of the domain that no mailbox here can have.
				stop(cpsource.ForwardUnknown)
			default:
				to = append(to, address)
			}
		}
		seen[name] = done
	}
	follow(name)
	slices.Sort(to)
	if to = slices.Compact(to); len(to) > maxForwardTo {
		stop(OldForwardMany)
		to = to[:maxForwardTo]
	}
	if !validMailboxName(name) {
		stop(OldForwardName)
	}
	return append([]string{}, to...), why
}

// oldForwarding says of each address what could be made of it here, where m
// is what this server has now.
func oldForwarding(domain string, boxes []cpsource.Mailbox, read oldForwards, m mailState) *OldForwarding {
	old := oldAddresses{domain, map[string]bool{}, map[string]cpsource.Forward{}}
	for _, b := range boxes {
		old.boxes[strings.ToLower(b.Name)] = true
	}
	for _, f := range read.forwarders {
		old.forwards[f.Name] = f
	}
	out := &OldForwarding{Unread: read.unread, Forwarders: []OldForwarder{}, DomainTo: read.domainTo, Autoresponders: append([]string{}, read.autoresponders...), Lists: append([]string{}, read.list...)}
	for _, forward := range read.forwarders {
		f := OldForwarder{Name: forward.Name, Status: OldForwardFree}
		f.To, f.Why = old.ends(f.Name)
		i := slices.IndexFunc(m.lists, func(l stalwartList) bool { return l.DomainID == m.domain.ID && l.Name == f.Name })
		switch {
		case old.boxes[f.Name] && len(f.To) == 0 && f.Why == "":
			// It leads to its own mailbox alone.
			continue
		case i >= 0 && f.Why == "" && sameAddresses(m.lists[i].To, f.To):
			f.Status = OldForwardHere
		case i >= 0:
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
	return out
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
	case d.Why == cpsource.ForwardFail && len(d.To) == 0, d.Why == "" && len(d.To) == 0 && d.Name == "":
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
