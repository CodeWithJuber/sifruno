package api

import (
	"context"
	"errors"
	"net/netip"
	"strconv"
	"strings"
)

// Whether a domain's SPF record lets this server send its mail, as a
// receiving mail server works it out (RFC 7208), for Mail health. Only what
// can allow this server is followed: ip4, a, mx, include and redirect. The
// DNS questions are counted as a receiver counts them, and more than 10 make
// the record broken for every receiver. exists, ptr and a name with a macro
// in it (%{...}) count, and allow nothing here. This server is allowed by its
// public IPv4 address, or by its mail host's name where a or mx names that
// host, which is how the record the panel writes ("v=spf1 mx ~all") allows it.

// spfMaxDepth is how many records deep include and redirect are followed.
const spfMaxDepth = 5

// What evaluating a record gives.
type spfResult int

const (
	spfPass       spfResult = iota // this server may send
	spfNotAllowed                  // it may not (-all, ~all, ?all, or nothing matched)
	spfNone                        // the name has no SPF record
	spfBroken                      // a receiver takes the record as broken (permerror)
	spfNoAnswer                    // a question got no answer (temperror)
)

// Why a record is broken.
const (
	spfWhyLookups = "too_many_lookups"
	spfWhyBroken  = "broken"
)

var errSPFTooDeep = errors.New("the SPF record includes records more than 5 deep; the panel does not follow them further")

type spfCheck struct {
	ctx      context.Context
	ask      *mailAsk
	ours     netip.Addr // this server's public IPv4; invalid when not known
	mailHost string
	lookups  int
	why      string // with spfBroken: spfWhyLookups or spfWhyBroken
	detail   string // with spfBroken: what was broken, for Technical details
	err      error  // with spfNoAnswer: the question that had none
}

// spfRecords picks the SPF records out of a name's TXT records.
func spfRecords(texts []string) []string {
	var out []string
	for _, t := range texts {
		if _, ok := spfTerms(t); ok {
			out = append(out, t)
		}
	}
	return out
}

func (s *spfCheck) broken(why, detail string) spfResult {
	s.why, s.detail = why, detail
	return spfBroken
}

// count adds one DNS question, and says whether the record is still within
// the limit.
func (s *spfCheck) count() bool {
	s.lookups++
	return s.lookups <= maxSPFLookups
}

// record evaluates the SPF record of name, reached through include or
// redirect at depth.
func (s *spfCheck) record(name string, depth int) spfResult {
	if depth > spfMaxDepth {
		s.err = errSPFTooDeep
		return spfNoAnswer
	}
	texts, _, err := s.ask.txt(s.ctx, name)
	if dnsProblem(err) != "" {
		s.err = err
		return spfNoAnswer
	}
	found := spfRecords(texts)
	switch len(found) {
	case 0:
		return spfNone
	case 1:
		return s.evaluate(name, found[0], depth)
	}
	return s.broken(spfWhyBroken, name+" has more than one SPF record")
}

// evaluate goes through one record's terms in order: the first mechanism
// that matches decides, by its qualifier.
func (s *spfCheck) evaluate(domain, record string, depth int) spfResult {
	terms, _ := spfTerms(record)
	redirect, all := "", false
	for _, term := range terms {
		mechanism, qualifier := spfMechanism(term)
		name, value, modifier := strings.Cut(mechanism, "=")
		if modifier && !strings.ContainsAny(name, ":/") {
			if name == "redirect" {
				redirect = value
			}
			continue
		}
		kind, arg := mechanism, ""
		if at := strings.IndexAny(mechanism, ":/"); at >= 0 {
			kind, arg = mechanism[:at], mechanism[at:]
		}
		matched := false
		switch kind {
		case "all":
			matched, all = true, true
		case "ip4":
			prefix, ok := spfPrefix(strings.TrimPrefix(arg, ":"))
			if !ok {
				return s.broken(spfWhyBroken, "not an IPv4 address: "+term)
			}
			matched = s.ours.IsValid() && prefix.Contains(s.ours)
		case "ip6":
		case "a", "mx":
			if !s.count() {
				return s.broken(spfWhyLookups, "more than 10 DNS lookups")
			}
			target, bits, ok := spfTarget(arg, domain)
			if !ok {
				return s.broken(spfWhyBroken, "not a mechanism: "+term)
			}
			var result spfResult
			if matched, result = s.leadsHere(kind, target, bits); result == spfNoAnswer {
				return result
			}
		case "include":
			if !s.count() {
				return s.broken(spfWhyLookups, "more than 10 DNS lookups")
			}
			target := strings.TrimPrefix(arg, ":")
			if target == "" || strings.Contains(target, "%") {
				continue
			}
			switch s.record(target, depth+1) {
			case spfPass:
				matched = true
			case spfNone:
				return s.broken(spfWhyBroken, "include:"+target+" has no SPF record")
			case spfBroken:
				return spfBroken
			case spfNoAnswer:
				return spfNoAnswer
			}
		case "exists", "ptr":
			if !s.count() {
				return s.broken(spfWhyLookups, "more than 10 DNS lookups")
			}
		default:
			return s.broken(spfWhyBroken, "not a mechanism: "+term)
		}
		if matched {
			if qualifier == '+' {
				return spfPass
			}
			return spfNotAllowed
		}
	}
	if redirect == "" || all {
		return spfNotAllowed
	}
	if !s.count() {
		return s.broken(spfWhyLookups, "more than 10 DNS lookups")
	}
	if strings.Contains(redirect, "%") {
		return spfNotAllowed
	}
	switch result := s.record(redirect, depth+1); result {
	case spfNone:
		return s.broken(spfWhyBroken, "redirect="+redirect+" has no SPF record")
	default:
		return result
	}
}

// leadsHere says whether the a or mx mechanism for target matches this
// server: target (a) or one of its mail servers (mx, at most 10) is the mail
// host, or has an IPv4 address in the same /bits as this server's.
func (s *spfCheck) leadsHere(kind, target string, bits int) (bool, spfResult) {
	hosts := []string{target}
	if kind == "mx" {
		found, _, err := s.ask.mx(s.ctx, target)
		if dnsProblem(err) != "" {
			s.err = err
			return false, spfNoAnswer
		}
		hosts = hosts[:0]
		for _, r := range found[:min(len(found), 10)] {
			hosts = append(hosts, mxHost(r.Host))
		}
	}
	for _, host := range hosts {
		if host == s.mailHost {
			return true, spfPass
		}
	}
	if !s.ours.IsValid() {
		return false, spfPass
	}
	for _, host := range hosts {
		if host == "." || strings.Contains(host, "%") {
			continue
		}
		addrs, err := s.ask.ipv4(s.ctx, host)
		if dnsProblem(err) != "" {
			s.err = err
			return false, spfNoAnswer
		}
		for _, addr := range addrs {
			if prefix, err := addr.Prefix(bits); err == nil && prefix.Contains(s.ours) {
				return true, spfPass
			}
		}
	}
	return false, spfPass
}

// spfPrefix reads an ip4 mechanism's address, with or without /bits.
func spfPrefix(text string) (netip.Prefix, bool) {
	if !strings.Contains(text, "/") {
		text += "/32"
	}
	prefix, err := netip.ParsePrefix(text)
	return prefix.Masked(), err == nil && prefix.Addr().Is4()
}

// spfTarget reads an a or mx mechanism's argument: ":name" or nothing (the
// record's own domain), then "/bits" for IPv4 and "//bits" for IPv6.
func spfTarget(arg, domain string) (string, int, bool) {
	target, cidr := domain, arg
	if rest, ok := strings.CutPrefix(arg, ":"); ok {
		target, cidr = rest, ""
		if at := strings.Index(rest, "/"); at >= 0 {
			target, cidr = rest[:at], rest[at:]
		}
	}
	bits := 32
	if four, ok := strings.CutPrefix(cidr, "/"); ok && !strings.HasPrefix(four, "/") {
		four, _, _ = strings.Cut(four, "/")
		n, err := strconv.Atoi(four)
		if err != nil || n < 0 || n > 32 {
			return "", 0, false
		}
		bits = n
	}
	target = strings.ToLower(strings.TrimSuffix(target, "."))
	return target, bits, target != ""
}
