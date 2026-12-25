package hostaccounts

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

// What the panel is told beforehand is what the broker does: each set that
// CheckDNSRecordSet takes is written, and each it refuses is refused with
// the same error.
func TestCheckDNSRecordSetIsTheBrokersOwnRule(t *testing.T) {
	s, _, a := dnsStore(t)
	z := enableFixture(t, s, a)
	many := make([]string, 101)
	for i := range many {
		many[i] = fmt.Sprintf("192.0.2.%d", i)
	}
	text := func(n int) string { return strings.Repeat("x", n) }
	for name, c := range map[string]struct {
		set  DNSRecordSet
		want error
	}{
		"an address":                {DNSRecordSet{"blog", "A", 300, []string{"192.0.2.1"}}, nil},
		"a wildcard":                {DNSRecordSet{"*.shop", "A", 300, []string{"192.0.2.1"}}, nil},
		"mail at the domain":        {DNSRecordSet{"@", "MX", 300, []string{"10 mail.example.net", "20 mx.example.net"}}, nil},
		"an escaped name":           {DNSRecordSet{`a\.b`, "A", 300, []string{"192.0.2.1"}}, ErrDNSRecordName},
		"a name of another script":  {DNSRecordSet{"m\u00fcnchen", "A", 300, []string{"192.0.2.1"}}, ErrDNSRecordName},
		"a name too long":           {DNSRecordSet{strings.Repeat("a.", 125) + "a", "A", 300, []string{"192.0.2.1"}}, ErrDNSRecordName},
		"no value":                  {DNSRecordSet{"a", "A", 300, []string{""}}, ErrInvalid},
		"a type it does not host":   {DNSRecordSet{"a", "SRV", 300, []string{"0 5 443 a.example.net."}}, ErrInvalid},
		"a CNAME at the domain":     {DNSRecordSet{"@", "CNAME", 300, []string{"a.example.net"}}, ErrInvalid},
		"two CNAMEs":                {DNSRecordSet{"a", "CNAME", 300, []string{"a.example.net", "b.example.net"}}, ErrInvalid},
		"no mail server":            {DNSRecordSet{"@", "MX", 300, []string{"0 ."}}, ErrInvalid},
		"a text of another script":  {DNSRecordSet{"a", "TXT", 300, []string{"caf\u00e9"}}, ErrInvalid},
		"a text too long":           {DNSRecordSet{"a", "TXT", 300, []string{text(4001)}}, ErrInvalid},
		"too many values":           {DNSRecordSet{"a", "A", 300, many}, ErrDNSSetTooLarge},
		"values together too large": {DNSRecordSet{"a", "TXT", 300, []string{text(4000), text(3999), text(3998), text(3997), text(3996)}}, ErrDNSSetTooLarge},
		"a time to live too short":  {DNSRecordSet{"a", "A", 1, []string{"192.0.2.1"}}, ErrInvalid},
	} {
		if got := CheckDNSRecordSet(a.Domain, c.set); !errors.Is(got, c.want) || got == nil != (c.want == nil) {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
		after, err := s.setDNSRecords(t.Context(), a.ID, DNSRecordsInput{ExpectedRevision: a.Revision, ExpectedSerial: z.Serial, Name: c.set.Name, Type: c.set.Type, TTL: c.set.TTL, Values: c.set.Values}, "admin")
		if (err == nil) != (c.want == nil) || err != nil && !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: the broker answers %v", name, err)
		}
		if err == nil {
			z = after
		}
	}
	for ttl, want := range map[uint32]uint32{0: 60, 1: 60, 60: 60, 14400: 14400, 604800: 86400} {
		if got := DNSTTL(ttl); got != want {
			t.Errorf("DNSTTL(%d) = %d, want %d", ttl, got, want)
		}
	}
}

func TestDNSSetsFit(t *testing.T) {
	var sets []DNSRecordSet
	for i := range 500 {
		sets = append(sets, DNSRecordSet{Name: fmt.Sprintf("r%d", i), Type: "A", TTL: 300, Values: []string{"192.0.2.1"}})
	}
	if !DNSSetsFit(sets) || DNSSetsFit(append(sets, sets[0])) {
		t.Error("a zone holds 500 sets and no more")
	}
	sets = nil
	for i := range 140 {
		sets = append(sets, DNSRecordSet{Name: fmt.Sprintf("r%d", i), Type: "TXT", TTL: 300, Values: []string{strings.Repeat("x", 4000)}})
	}
	if DNSSetsFit(sets) {
		t.Error("a zone larger than the broker answers fits")
	}
}

func TestDNSKeptChangesIsDNSKeptForEach(t *testing.T) {
	sets := []DNSRecordSet{{"@", "A", 300, []string{"203.0.113.10"}}, {"@", "NS", 300, []string{"ns1.example.com"}}, {"ns1", "A", 300, []string{"203.0.113.10"}}}
	keep := DNSKeep{Aliases: []string{"shop.example.com"}, Address: "203.0.113.10"}
	changes := []DNSRecordSet{{"www", "A", 300, []string{"192.0.2.1"}}, {"*", "A", 300, []string{"192.0.2.1"}}, {"ns1", "TXT", 300, []string{"x"}}, {"blog", "A", 300, []string{"192.0.2.1"}}, {"shop", "A", 300, []string{"203.0.113.10"}}, {"*", "A", 300, []string{"192.0.2.1"}}}
	got := DNSKeptChanges(sets, "example.com", keep, changes)
	for i, c := range changes {
		if want := DNSKept(sets, "example.com", keep, c); got[i] != want {
			t.Errorf("%s %s: %q, want %q", c.Name, c.Type, got[i], want)
		}
	}
	if DNSNameOfOther("blog", "example.com", []string{"other.test"}) || !DNSNameOfOther("a.blog", "example.com", []string{"blog.example.com"}) || !DNSNameOfOther("*", "example.com", []string{"blog.example.com"}) {
		t.Error("names of other accounts")
	}
}
