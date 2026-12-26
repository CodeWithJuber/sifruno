package cpsource

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func TestParseAliases(t *testing.T) {
	forwards, fallback, ok, err := ParseAliases([]byte(`# a comment
info@Example.com: One@example.net, two@example.net,one@example.net

sales@example.com : info@example.com,
	three@example.net
help@example.com: "|/home/shop/bin/answer secret --to help@example.com"
none@example.com:  :fail: No such person, here
info@example.com: later@example.net
	and@example.net
box@example.com	shop
*: :blackhole:
`), "example.com")
	want := []Forward{
		{Name: "box", Kind: ForwardUser},
		{Name: "help", Kind: ForwardProgram},
		{Name: "info", To: []string{"one@example.net", "two@example.net"}},
		{Name: "none", Kind: ForwardFail},
		{Name: "sales", To: []string{"info@example.com", "three@example.net"}},
	}
	if err != nil || !ok || !reflect.DeepEqual(forwards, want) || !reflect.DeepEqual(fallback, Forward{Kind: ForwardBlackhole}) {
		t.Errorf("read %+v, %+v %v %v", forwards, fallback, ok, err)
	}

	// Without the line of the default address nothing is said of it.
	forwards, fallback, ok, err = ParseAliases([]byte("info@example.com: one@example.net\n"), "example.com")
	if err != nil || ok || len(forwards) != 1 || !reflect.DeepEqual(fallback, Forward{}) {
		t.Errorf("without a default address: %+v %+v %v %v", forwards, fallback, ok, err)
	}
	if forwards, _, ok, err = ParseAliases(nil, "example.com"); err != nil || ok || len(forwards) != 0 {
		t.Errorf("an empty file: %v %v %v", forwards, ok, err)
	}
	if _, fallback, ok, err = ParseAliases([]byte("*: shop"), "example.com"); err != nil || !ok || fallback.Kind != ForwardUser {
		t.Errorf("only a default address: %+v %v %v", fallback, ok, err)
	}
}

// One address with too many destinations says so and hides no other; the
// default address with too many is not known.
func TestParseAliasesOneWithTooMany(t *testing.T) {
	var most []string
	for i := range MaxDestinationsOf {
		most = append(most, fmt.Sprintf("p%03d@example.net", i))
	}
	long := strings.Join(most, ",")
	forwards, _, ok, err := ParseAliases([]byte("all@example.com: "+long+",one@example.net\nhelp@example.com: |/bin/answer,"+long+",one@example.net\ninfo@example.com: one@example.net\njust@example.com: "+long+"\n*: "+long+",one@example.net\n"), "example.com")
	want := []Forward{
		{Name: "all", To: most, Kind: ForwardMany},
		{Name: "help", Kind: ForwardProgram},
		{Name: "info", To: []string{"one@example.net"}},
		{Name: "just", To: most},
	}
	if err != nil || ok || !reflect.DeepEqual(forwards, want) {
		t.Errorf("%+v %v %v", forwards, ok, err)
	}
}

func TestParseAliasesRefuses(t *testing.T) {
	var many, wide strings.Builder
	for i := range MaxForwards + 1 {
		fmt.Fprintf(&many, "a%d@example.com: b@example.net\n", i)
	}
	for i := range 60 {
		fmt.Fprintf(&wide, "a%d@example.com: %s\n", i, strings.TrimSuffix(strings.Repeat("b@example.net,", MaxDestinationsOf), ","))
	}
	for name, file := range map[string]string{
		"another domain's address":  "info@example.net: a@example.org\n",
		"a bare name":               "info: a@example.org\n",
		"a line that leads nowhere": "info@example.com:\n",
		"a quoted key":              "\"info\"@example.com: a@example.org\n",
		"it begins in the middle":   "  a@example.org\n",
		"no key":                    ": a@example.org\n",
		"too many lines":            many.String(),
		"too many destinations":     wide.String(),
		"too long":                  strings.Repeat("#", MaxOutput+1),
	} {
		if got, _, _, err := ParseAliases([]byte(file), "example.com"); err != ErrOutput || got != nil {
			t.Errorf("%s: %v %v", name, got, err)
		}
	}
}

func TestParseDomainAlias(t *testing.T) {
	for file, want := range map[string]string{"": "", "example.com: Example.net\n": "example.net", "example.com: example.net\nexample.com: example.org\n": "example.net"} {
		if to, err := ParseDomainAlias([]byte(file), "example.com"); err != nil || to != want {
			t.Errorf("%q: %q %v", file, to, err)
		}
	}
	for _, file := range []string{"example.org: example.net\n", "example.com: 192.0.2.1\n", "example.com: a@example.net\n", "example.com:\n", "example.com: example.net\nother.example: example.net\n"} {
		if to, err := ParseDomainAlias([]byte(file), "example.com"); err != ErrOutput || to != "" {
			t.Errorf("%q: %q %v", file, to, err)
		}
	}
}

func FuzzParseAliases(f *testing.F) {
	f.Add("info@example.com: a@example.net,\n b\n*: :fail: no\n")
	f.Fuzz(func(t *testing.T, file string) {
		forwards, _, _, err := ParseAliases([]byte(file), "example.com")
		seen := map[string]bool{}
		for _, forward := range forwards {
			if err != nil || forward.Name == "" || seen[forward.Name] || len(forward.To) == 0 && forward.Kind == "" {
				t.Fatalf("%q: %+v %v", file, forwards, err)
			}
			seen[forward.Name] = true
		}
		_, _ = ParseDomainAlias([]byte(file), "example.com")
	})
}

func TestShadowMailboxes(t *testing.T) {
	got, err := ShadowMailboxes([]byte("info:$6$a$b:17073::::::\nshut:*LOCKED*$6$a$b:17073::::::\nout:!$6$a$b\nout:$6$a$b\n:$6$a$b\n../x:y\nno line\na\x01b:c\nempty:\n"))
	if want := map[string]bool{"info": false, "shut": true, "out": true, "empty": false}; err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("read %v %v", got, err)
	}
	var many strings.Builder
	for i := range MaxMailboxes + 1 {
		fmt.Fprintf(&many, "a%d:x\n", i)
	}
	if _, err = ShadowMailboxes([]byte(many.String())); err != ErrTooManyMailboxes {
		t.Errorf("5,001 mailboxes: %v", err)
	}
	if _, err = ShadowMailboxes(make([]byte, maxMailShadow+1)); err != ErrOutput {
		t.Errorf("a file that is too long: %v", err)
	}
}
