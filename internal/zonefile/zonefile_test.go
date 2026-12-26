package zonefile

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

func load(t testing.TB, name string) string {
	t.Helper()
	raw, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func show(sets []Set) []string {
	out := make([]string, len(sets))
	for i, s := range sets {
		out[i] = fmt.Sprintf("%s %s %d %s", s.Name, s.Type, s.TTL, strings.Join(s.Values, "|"))
		if s.Outside {
			out[i] = "outside " + out[i]
		}
		if s.Broken {
			out[i] = "broken " + out[i]
		}
	}
	return out
}

func TestReadExports(t *testing.T) {
	sets, err := Read(load(t, "cpanel.db"), "example.com")
	if err != nil {
		t.Fatal(err)
	}
	got := show(sets)
	for _, want := range []string{
		"@ NS 86400 ns1.example.net|ns2.example.net", "@ A 14400 198.51.100.7", "@ MX 14400 0 example.com", "mail CNAME 14400 example.com", "www CNAME 14400 example.com",
		"@ TXT 14400 v=spf1 +a +mx +ip4:198.51.100.7 ~all", "_autodiscover._tcp SRV 14400 0 0 443 cpanelemaildiscovery.cpanel.net.", "_caldavs._tcp TXT 14400 path=/", "shop CNAME 14400 shops.example.org",
	} {
		if !slices.Contains(got, want) {
			t.Errorf("no %q in\n%s", want, strings.Join(got, "\n"))
		}
	}
	// A key in two strings, the second as cPanel once wrote them: one text.
	i := slices.IndexFunc(sets, func(s Set) bool { return !s.Outside && s.Name == "default._domainkey" && s.Type == "TXT" })
	if i < 0 {
		t.Fatal("no DKIM key")
	}
	if key := sets[i]; len(key.Values) != 1 || !strings.HasPrefix(key.Values[0], "v=DKIM1; k=rsa; p=MIIB") || !strings.HasSuffix(key.Values[0], "IDAQAB;") || strings.Contains(key.Values[0], `"`) {
		t.Errorf("%q", key.Values)
	}
	if len(sets) != 23 {
		t.Errorf("%d sets\n%s", len(sets), strings.Join(got, "\n"))
	}
	sets, err = Read(load(t, "cloudflare.txt"), "example.com")
	if err != nil {
		t.Fatal(err)
	}
	if got, want := show(sets), []string{
		"example.com SOA 3600 ada.ns.cloudflare.com. dns.cloudflare.com. 2050000000 10000 2400 604800 3600", // its final dot is missing in the export
		"@ NS 86400 ada.ns.cloudflare.com|bob.ns.cloudflare.com", "@ A 1 198.51.100.7", "v6 AAAA 1 2001:db8::10", `@ CAA 1 0 issue "letsencrypt.org"`, "www CNAME 1 example.com",
		"@ MX 1 10 mx1.mail.example.net|20 mx2.mail.example.net", "@ TXT 1 site-verification=abc123|v=spf1 include:_spf.mail.example.net ~all",
	}; !slices.Equal(got, want) {
		t.Errorf("%s", strings.Join(got, "\n"))
	}
}

func TestRead(t *testing.T) {
	long := strings.Repeat("k", 300)
	for name, c := range map[string]struct {
		text string
		want []string
	}{
		"names relative, absolute, omitted and by $ORIGIN": {
			"$ORIGIN example.com.\n$TTL 300\n@ A 192.0.2.1\n  A 192.0.2.2\nwww.example.com. 60 IN A 192.0.2.3\n$ORIGIN sub.example.com.\na 1h IN A 192.0.2.4\n",
			[]string{"@ A 300 192.0.2.1|192.0.2.2", "www A 60 192.0.2.3", "a.sub A 3600 192.0.2.4"},
		},
		"no time to live in the file":      {"a A 192.0.2.1", []string{"a A 3600 192.0.2.1"}},
		"Windows line ends and a mark":     {"\ufeff@ 60 IN A 192.0.2.1\r\nb 60 IN A 192.0.2.2\r\n", []string{"@ A 60 192.0.2.1", "b A 60 192.0.2.2"}},
		"a record twice, the lower time":   {"a 600 IN A 192.0.2.1\na 300 IN A 192.0.2.1\nA 900 IN A 192.0.2.2", []string{"a A 300 192.0.2.1|192.0.2.2"}},
		"capitals":                         {"WWW IN CNAME Shop.Example.NET.\n@ MX 010 MAIL.example.com.", []string{"www CNAME 3600 shop.example.net", "@ MX 3600 10 mail.example.com"}},
		"escaped letters are the letters":  {`\119ww A 192.0.2.1` + "\n" + `a\.b A 192.0.2.2`, []string{"www A 3600 192.0.2.1", `a\.b A 3600 192.0.2.2`}},
		"a dot inside a label":             {`a\.example.com. A 192.0.2.1` + "\n" + `b\. A 192.0.2.2` + "\n. A 192.0.2.3", []string{`outside a\.example.com A 3600 192.0.2.1`, `b\. A 3600 192.0.2.2`, "outside . A 3600 192.0.2.3"}},
		"a wildcard":                       {"* A 192.0.2.1\n*.shop CNAME @", []string{"* A 3600 192.0.2.1", "*.shop CNAME 3600 example.com"}},
		"another alphabet":                 {"m\u00fcnchen A 192.0.2.1\nxn--mnchen-3ya A 192.0.2.2", []string{"m\u00fcnchen A 3600 192.0.2.1", "xn--mnchen-3ya A 3600 192.0.2.2"}},
		"names of other domains":           {"other.test. A 192.0.2.1\nevilexample.com. A 192.0.2.2", []string{"outside other.test A 3600 192.0.2.1", "outside evilexample.com A 3600 192.0.2.2"}},
		"a text's strings, quotes, bytes":  {`a TXT "v=x; " "p=1"` + "\n" + `b TXT "say \"hi\" \\ \065"` + "\n" + `c TXT "caf\195\169"` + "\n" + `d TXT ""` + "\n" + `e TXT bare; comment`, []string{"a TXT 3600 v=x; p=1", `b TXT 3600 say "hi" \ A`, "c TXT 3600 caf\u00e9", "d TXT 3600 ", "e TXT 3600 bare"}},
		"a text longer than one string":    {`a TXT "` + long + `"`, []string{"a TXT 3600 " + long}},
		"a text over several lines":        {"a TXT ( \"one \"\n  \"two\" )\nb A 192.0.2.1", []string{"a TXT 3600 one two", "b A 3600 192.0.2.1"}},
		"types it does not know, a class":  {"a TYPE65300 \\# 2 abcd\nv CH TXT \"x\"\n_s._tcp SRV 0 5 443 h.example.net.", []string{"a TYPE65300 3600 \\# 2 abcd", `v CH TXT 3600 x`, "_s._tcp SRV 3600 0 5 443 h.example.net."}},
		"a mail server that is no server":  {"@ MX 0 .", []string{"@ MX 3600 0 ."}},
		"no value":                         {"a A\n", []string{"a A 3600 "}},
		"an IPv4 address written as IPv6":  {"a AAAA ::ffff:192.0.2.1", []string{"a AAAA 3600 ::ffff:192.0.2.1"}},
		"a hosted type in the generic way": {`a A \# 4 c0000201`, []string{"a A 3600 192.0.2.1"}},
	} {
		sets, err := Read(c.text, "example.com")
		if got := show(sets); err != nil || !slices.Equal(got, c.want) {
			t.Errorf("%s: %v\n%q\nwant\n%q", name, err, got, c.want)
		}
	}
}

// A file of the domain above is read as that zone, whose short names are not
// this domain's; one of another domain, or of a domain below, is refused.
func TestReadKnowsWhoseZoneItIs(t *testing.T) {
	parent := "example.com. IN SOA ns1.example.net. root.example.net. 1 2 3 4 5\nmail A 192.0.2.1\nshop A 192.0.2.2\nwww.shop A 192.0.2.3\n"
	sets, err := Read(parent, "shop.example.com")
	if got := show(sets); err != nil || !slices.Equal(got[1:], []string{"outside mail.example.com A 3600 192.0.2.1", "@ A 3600 192.0.2.2", "www A 3600 192.0.2.3"}) {
		t.Fatalf("%v %q", err, got)
	}
	for _, domain := range []string{"example.org", "com", "ample.com"} {
		var other *OtherZoneError
		if sets, err = Read(parent, domain); !errors.As(err, &other) || other.Zone != "example.com" || sets != nil {
			t.Errorf("%s: %v %q", domain, err, show(sets))
		}
	}
}

func TestReadRefuses(t *testing.T) {
	for name, c := range map[string]struct {
		text string
		want error
	}{
		"nothing":               {"", ErrEmpty},
		"comments only":         {"; a zone\n\n;; nothing in it\n$TTL 300\n", ErrEmpty},
		"too much text":         {strings.Repeat("; \n", MaxBytes/3+1), ErrTooLarge},
		"too many records":      {strings.Repeat("a A 192.0.2.1\n", MaxRecords+1), ErrTooMany},
		"$INCLUDE":              {"$INCLUDE /etc/passwd\n", ErrDirective},
		"$generate":             {"a A 192.0.2.1\n$generate 1-65535 h$ A 192.0.2.1\n", ErrDirective},
		"a directive in pieces": {"()$GEN(\n)ERATE 1-9 h$ A 192.0.2.1\n", ErrDirective},
		"and with a return":     {"$\rINCLUDE /etc/passwd\n", ErrDirective},
	} {
		if sets, err := Read(c.text, "example.com"); !errors.Is(err, c.want) || sets != nil {
			t.Errorf("%s: %v %q", name, err, show(sets))
		}
	}
	for text, want := range map[string]SyntaxError{
		"a A 192.0.2.1\nb A 999.1.1.1\nc A 192.0.2.3\n": {2, "999.1.1.1"},
		"<html>\n<body>": {1, "<html>"},
		"a A 192.0.2.1\n\nshop 300 IN ALIAS x.example.net.\n": {3, "ALIAS"},
		"a TXT \"" + "never closed":                           {1, ""},
		"a A 192.0.2.1\nb A \n":                               {2, ""},
		"b 300 IN " + strings.Repeat("x", 5000):               {1, strings.Repeat("x", maxNear) + "…"},
	} {
		var e *SyntaxError
		if _, err := Read(text, "example.com"); !errors.As(err, &e) || *e != want {
			t.Errorf("%.40q: %v, want %v", text, err, &want)
		}
	}
}

// The largest text it takes costs little, whatever it holds.
func TestReadIsQuick(t *testing.T) {
	for name, unit := range map[string]string{
		"brackets": "(", "quotes": `"`, "backslashes": `\`, "comments in a bracket": "(;x\n", "one word": "a", "blanks": " ", "records": "a A 192.0.2.1\n", "text": `a TXT "x" "y" "z"` + "\n",
	} {
		began := time.Now()
		_, _ = Read(strings.Repeat(unit, MaxBytes/len(unit)), "example.com")
		if took := time.Since(began); took > 2*time.Second {
			t.Errorf("%s: %v", name, took)
		}
	}
	began := time.Now()
	_, _ = Read("a TXT ("+strings.Repeat("x ", MaxBytes/2-10)+")", "example.com")
	if took := time.Since(began); took > 2*time.Second {
		t.Errorf("one text of many strings: %v", took)
	}
}
