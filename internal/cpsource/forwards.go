package cpsource

import (
	"encoding/json"
	"net"
	"slices"
	"strings"
)

// Where the mail of a domain's addresses goes on the old server besides its
// mailboxes: forwarders, the default address, and what does not come along.
//
// The calls are UAPI ones that only list, of module Email, at
// https://api.docs.cpanel.net/specifications/cpanel.openapi/ (read
// 2026-12-26, version 11.140): email-forwarding/email-list_forwarders,
// email-accounts/email-list_default_address,
// email-forwarding/email-list_domain_forwarders,
// email-accounts/email-list_auto_responders, mailing-lists/email-list_lists.
//
// Their reference says of a forwarder that dest is "The forwarded address."
// and forward "The forwarded mail's destination.", and shows one address for
// each. add_forwarder's answer names the other destinations: ":fail:",
// ":blackhole:", "The path to an application" and "A username - The system
// forwards mail to this system account.". A default address is one of the
// same.
//
// It does not say how they are written. ASSUMED: as Exim, cPanel's mail
// server, writes the items of a redirection
// (https://www.exim.org/exim-html-current/doc/html/spec_html/ch-the_redirect_router.html,
// sections 4 and 6): several with commas between them; a command after "|";
// a path after "/"; :fail:, :defer:, :blackhole: and :include:, the first two
// with a text behind them; an item in double quotes when it holds a comma.
// Several lines with one dest are one address with several destinations
// (delete_forwarder takes an address and one of its destinations). What has
// another form is ForwardUnknown, and only read as that.

// Bounds on these answers, which are of one domain: the lines of each, and
// what the forwarders lead to, all of them together and one of them. What is
// beyond the first two is ErrOutput as a whole, since a part of it would look
// like all. One forwarder beyond the last is ForwardMany, and hides no other.
const (
	MaxForwards       = 1000
	MaxDestinations   = 5000
	MaxDestinationsOf = 100
)

// What an address passes its mail on to that is no address.
const (
	ForwardProgram   = "program"
	ForwardFile      = "file" // or a program: cPanel writes both as a path
	ForwardUser      = "user"
	ForwardFail      = "fail"
	ForwardBlackhole = "blackhole"
	ForwardDefer     = "defer"
	ForwardInclude   = "include"
	ForwardUnknown   = "unknown"
	ForwardMany      = "many" // more than MaxDestinationsOf: To are the first that were read
)

// Forward is where the mail of one address goes. Name is the part before the
// @, in lower case. To are the addresses among its destinations, in lower
// case, sorted, each once, as the old server wrote them: whoever uses one
// checks it. Kind is what the first of its other destinations is, "" when it
// has none. What stood there is not kept: a command can hold a secret.
type Forward struct {
	Name string
	To   []string
	Kind string
}

func emailCommand(user, domain, call string) (string, error) {
	if !UserPattern.MatchString(user) || !ValidDomain(domain) {
		return "", ErrOutput
	}
	return uapi + " --output=json --user=" + user + " Email " + call + " domain=" + domain, nil
}

// ForwardersCommand lists the forwarders of one domain of the account.
func ForwardersCommand(user, domain string) (string, error) {
	return emailCommand(user, domain, "list_forwarders")
}

// DefaultAddressCommand says where mail to addresses that do not exist goes.
func DefaultAddressCommand(user, domain string) (string, error) {
	return emailCommand(user, domain, "list_default_address user="+user)
}

// DomainForwarderCommand says whether such mail goes to another domain.
func DomainForwarderCommand(user, domain string) (string, error) {
	return emailCommand(user, domain, "list_domain_forwarders")
}

// AutorespondersCommand lists the addresses that answer by themselves.
func AutorespondersCommand(user, domain string) (string, error) {
	return emailCommand(user, domain, "list_auto_responders")
}

// MailingListsCommand lists the domain's mailing lists.
func MailingListsCommand(user, domain string) (string, error) {
	return emailCommand(user, domain, "list_lists")
}

// emailRows are the lines of an answer. It fails when cPanel says that the
// call did not succeed, and never with what the answer says: that can hold
// people's addresses.
func emailRows[T any](out []byte) ([]T, error) {
	var raw struct {
		Result struct {
			Data   []T             `json:"data"`
			Status json.RawMessage `json:"status"`
		} `json:"result"`
	}
	if len(out) > MaxOutput || json.Unmarshal(out, &raw) != nil || !flag(raw.Result.Status) || len(raw.Result.Data) > MaxForwards {
		return nil, ErrOutput
	}
	return raw.Result.Data, nil
}

// nameAt is the part of a whole address of the domain before the @, in lower
// case. An address of another domain is none: cPanel was asked for this one,
// and version 60 had forward and dest the wrong way round for a while
// (CPANEL-6434).
func nameAt(address, domain string) (string, bool) {
	name, ok := strings.CutSuffix(strings.ToLower(strings.TrimSpace(address)), "@"+domain)
	return name, ok && name != "" && len(name) <= 254 && clean(name, 254) == name
}

// ParseForwarders reads ForwardersCommand: the domain's forwarding addresses
// by name.
func ParseForwarders(out []byte, domain string) ([]Forward, error) {
	rows, err := emailRows[struct {
		Dest    string `json:"dest"`
		Forward string `json:"forward"`
	}](out)
	if err != nil {
		return nil, err
	}
	byName, count, all := map[string]*Forward{}, map[string]int{}, 0
	for _, row := range rows {
		name, ok := nameAt(row.Dest, domain)
		if !ok {
			return nil, ErrOutput
		}
		f := byName[name]
		if f == nil {
			f = &Forward{Name: name}
			byName[name] = f
		}
		if count[name] > MaxDestinationsOf {
			continue // that is all there is to say of it
		}
		to, kind, n := destinations(row.Forward)
		if all += min(n, MaxDestinationsOf); all > MaxDestinations {
			return nil, ErrOutput
		}
		if count[name] += n; count[name] > MaxDestinationsOf && kind == "" {
			kind = ForwardMany
		}
		f.To = append(f.To, to...)
		if f.Kind == "" {
			f.Kind = kind
		}
	}
	forwards := make([]Forward, 0, len(byName))
	for _, f := range byName {
		slices.Sort(f.To)
		f.To = slices.Compact(f.To)
		f.To = f.To[:min(len(f.To), MaxDestinationsOf)]
		forwards = append(forwards, *f)
	}
	slices.SortFunc(forwards, func(a, b Forward) int { return strings.Compare(a.Name, b.Name) })
	return forwards, nil
}

// destinations reads one destination or several, n of them. Those after the
// first MaxDestinationsOf are counted and not read.
func destinations(text string) (to []string, kind string, n int) {
	text = strings.TrimSpace(text)
	bare := text
	if end := len(text) - 1; end > 0 && text[0] == '"' && text[end] == '"' {
		bare = text[1:end]
	}
	// The whole of it, before the commas: a command and a failure's text may
	// hold some.
	if kind = special(bare); kind != "" {
		return nil, kind, 1
	}
	n = strings.Count(text, ",") + 1
	for _, item := range strings.SplitN(strings.ToLower(text), ",", MaxDestinationsOf+1)[:min(n, MaxDestinationsOf)] {
		item = strings.TrimSpace(item)
		is := special(item)
		switch {
		case is != "":
		case strings.Contains(item, "@"):
			to = append(to, item)
			continue
		case UserPattern.MatchString(item):
			is = ForwardUser
		default:
			is = ForwardUnknown
		}
		if kind == "" {
			kind = is
		}
	}
	return to, kind, n
}

func special(item string) string {
	item = strings.ToLower(strings.TrimSpace(item))
	for _, s := range []struct{ start, kind string }{
		{"|", ForwardProgram}, {"/", ForwardFile}, {":fail:", ForwardFail}, {":blackhole:", ForwardBlackhole}, {":defer:", ForwardDefer}, {":include:", ForwardInclude},
	} {
		if strings.HasPrefix(item, s.start) {
			return s.kind
		}
	}
	return ""
}

// ParseDefaultAddress reads DefaultAddressCommand: where mail to addresses of
// the domain that do not exist goes, with an empty Name. The reference does
// not say what no line or a blank address means: that is ErrOutput, and not a
// domain that refuses this mail.
func ParseDefaultAddress(out []byte, domain string) (Forward, error) {
	rows, err := emailRows[struct {
		Domain  string `json:"domain"`
		Default string `json:"defaultaddress"`
	}](out)
	if err != nil {
		return Forward{}, err
	}
	// One line, and of this domain.
	if len(rows) != 1 || strings.ToLower(rows[0].Domain) != domain || strings.TrimSpace(rows[0].Default) == "" {
		return Forward{}, ErrOutput
	}
	to, kind, n := destinations(rows[0].Default)
	if n > MaxDestinationsOf {
		return Forward{}, ErrOutput
	}
	slices.Sort(to)
	return Forward{To: slices.Compact(to), Kind: kind}, nil
}

// ParseDomainForwarder reads DomainForwarderCommand: the domain that the mail
// to addresses that do not exist goes to, "" for none. An IP address has the
// form of a domain and is none.
func ParseDomainForwarder(out []byte, domain string) (string, error) {
	rows, err := emailRows[struct {
		Dest    string `json:"dest"`
		Forward string `json:"forward"`
	}](out)
	if err != nil || len(rows) == 0 {
		return "", err
	}
	to := strings.ToLower(rows[0].Forward)
	if len(rows) > 1 || strings.ToLower(rows[0].Dest) != domain || !ValidDomain(to) || net.ParseIP(to) != nil {
		return "", ErrOutput
	}
	return to, nil
}

// ParseAutoresponders reads AutorespondersCommand: the names of the addresses
// that answer by themselves.
func ParseAutoresponders(out []byte, domain string) ([]string, error) {
	rows, err := emailRows[struct {
		Email string `json:"email"`
	}](out)
	if err != nil {
		return nil, err
	}
	names := make([]string, len(rows))
	for i, row := range rows {
		names[i] = row.Email
	}
	return namesAt(names, domain)
}

// ParseMailingLists reads MailingListsCommand: the names of the lists.
func ParseMailingLists(out []byte, domain string) ([]string, error) {
	rows, err := emailRows[struct {
		List string `json:"list"`
	}](out)
	if err != nil {
		return nil, err
	}
	names := make([]string, len(rows))
	for i, row := range rows {
		names[i] = row.List
	}
	return namesAt(names, domain)
}

func namesAt(addresses []string, domain string) ([]string, error) {
	for i, address := range addresses {
		name, ok := nameAt(address, domain)
		if !ok {
			return nil, ErrOutput
		}
		addresses[i] = name
	}
	slices.Sort(addresses)
	return slices.Compact(addresses), nil
}
