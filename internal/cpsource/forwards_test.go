package cpsource

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
)

func TestForwardingCommands(t *testing.T) {
	const uapiAs = "/usr/local/cpanel/bin/uapi --output=json --user=fixtureacct Email "
	for want, command := range map[string]func(user, domain string) (string, error){
		uapiAs + "list_forwarders domain=fixture.test":                       ForwardersCommand,
		uapiAs + "list_default_address user=fixtureacct domain=fixture.test": DefaultAddressCommand,
		uapiAs + "list_domain_forwarders domain=fixture.test":                DomainForwarderCommand,
		uapiAs + "list_auto_responders domain=fixture.test":                  AutorespondersCommand,
		uapiAs + "list_lists domain=fixture.test":                            MailingListsCommand,
	} {
		if got, err := command("fixtureacct", "fixture.test"); err != nil || got != want {
			t.Errorf("%q %v", got, err)
		}
		for name, in := range map[string][2]string{
			"a user with a shell":   {"root;id", "fixture.test"},
			"a flag for a user":     {"-u", "fixture.test"},
			"a domain with a shell": {"fixtureacct", "fixture.test;id"},
			"a second parameter":    {"fixtureacct", "fixture.test user=root"},
			"no domain":             {"fixtureacct", ""},
		} {
			if got, err := command(in[0], in[1]); err == nil || got != "" {
				t.Errorf("%s was taken: %s", name, got)
			}
		}
	}
}

// uapiAnswer is the envelope cPanel's reference shows, with a list in it.
func uapiAnswer(rows ...map[string]string) []byte {
	raw, _ := json.Marshal(rows)
	return []byte(`{"apiversion":3,"func":"x","module":"Email","result":{"data":` + string(raw) + `,"errors":null,"messages":null,"metadata":{"transformed":1},"status":1,"warnings":null}}`)
}

func forwards(pairs ...string) []byte {
	rows := []map[string]string{}
	for i := 0; i < len(pairs); i += 2 {
		rows = append(rows, map[string]string{"dest": pairs[i], "forward": pairs[i+1], "html_dest": pairs[i], "uri_forward": "x"})
	}
	return uapiAnswer(rows...)
}

func TestForwarders(t *testing.T) {
	got, err := ParseForwarders(forwards(
		"Team@fixture.test", "b@elsewhere.example",
		"team@fixture.test", "A@Elsewhere.example",
		"team@FIXTURE.test", "a@elsewhere.example",
		"both@fixture.test", "x@elsewhere.example, info@fixture.test,",
		"news@fixture.test", "|/home/fixtureacct/bin/news --key=s3cret",
		"news@fixture.test", "me@elsewhere.example",
	), "fixture.test")
	// The comma at the end has nothing behind it: that is not a form known.
	want := []Forward{{"both", []string{"info@fixture.test", "x@elsewhere.example"}, "unknown"}, {"news", []string{"me@elsewhere.example"}, "program"}, {"team", []string{"a@elsewhere.example", "b@elsewhere.example"}, ""}}
	if err != nil || fmt.Sprintf("%+v", got) != fmt.Sprintf("%+v", want) {
		t.Fatalf("%+v %v", got, err)
	}
	if got, err = ParseForwarders(forwards(), "fixture.test"); err != nil || len(got) != 0 {
		t.Fatal(got, err)
	}
	if got, err = ParseForwarders([]byte(`{"result":{"data":null,"status":"1"}}`), "fixture.test"); err != nil || len(got) != 0 {
		t.Fatal(got, err)
	}
}

// Each form a destination has: only whole addresses are passed on, and
// nothing of the rest but what kind it is.
func TestDestinations(t *testing.T) {
	for text, want := range map[string]string{
		"x@elsewhere.example":                    "[x@elsewhere.example] ",
		" X@Elsewhere.example ":                  "[x@elsewhere.example] ",
		"x@a.example,y@b.example":                "[x@a.example y@b.example] ",
		"|/home/u/bin/ticket --password=s3cret":  "[] program",
		`"|/home/u/bin/ticket a,b"`:              "[] program",
		`" |/home/u/bin/ticket a@b.example,c"`:   "[] program",
		"/home/u/mail/archive":                   "[] file",
		"/dev/null":                              "[] file",
		":fail: No such person, ask x@a.example": "[] fail",
		`":fail: No such person"`:                "[] fail",
		":Fail:":                                 "[] fail",
		":blackhole:":                            "[] blackhole",
		`":blackhole:"`:                          "[] blackhole",
		":defer: come back, please":              "[] defer",
		":include:/home/u/list":                  "[] include",
		"fixtureacct":                            "[] user",
		"x@a.example, fixtureacct":               "[x@a.example] user",
		"x@a.example,|/home/u/s3cret":            "[x@a.example] program",
		"fixtureacct,|/home/u/s3cret":            "[] user",
		"":                                       "[] unknown",
		"x@a.example,":                           "[x@a.example] unknown",
		`\fixtureacct`:                           "[] unknown",
		`"fixtureacct"`:                          "[] unknown",
		":unknown:":                              "[] unknown",
		"no words for s3cret":                    "[] unknown",
		"#Exim filter":                           "[] unknown",
	} {
		to, kind, _ := destinations(text)
		if got := fmt.Sprint(to) + " " + kind; got != want || strings.Contains(got, "s3cret") {
			t.Errorf("%s: %s", text, got)
		}
	}
	// What a line has beyond the bound is counted and not read.
	if to, kind, n := destinations(strings.Repeat("x@a.example,", MaxDestinationsOf) + "|/home/u/s3cret,"); len(to) != MaxDestinationsOf || kind != "" || n != MaxDestinationsOf+2 {
		t.Error(len(to), kind, n)
	}
}

func TestForwardersThatCannotBeRead(t *testing.T) {
	many := make([]string, 0, 2*MaxForwards+2)
	for i := range MaxForwards {
		many = append(many, fmt.Sprintf("a%03d@fixture.test", i), "x@a.example")
	}
	if got, err := ParseForwarders(forwards(many...), "fixture.test"); err != nil || len(got) != MaxForwards {
		t.Fatal(got, err)
	}
	// Destinations: as many as may be in one forwarder, on one line or on
	// several, and in all.
	one := strings.Repeat("x@a.example,", MaxDestinationsOf-1) + "y@a.example"
	full := []string{"other@fixture.test", "y@a.example", "other@fixture.test", one[len("x@a.example,"):]}
	for i := range MaxDestinations/MaxDestinationsOf - 1 {
		full = append(full, fmt.Sprintf("b%03d@fixture.test", i), one)
	}
	if got, err := ParseForwarders(forwards(full...), "fixture.test"); err != nil || len(got) != MaxDestinations/MaxDestinationsOf || len(got[0].To) != 2 {
		t.Fatal(got, err)
	}
	for name, out := range map[string][]byte{
		"not JSON":              []byte("Segmentation fault"),
		"nothing":               nil,
		"no status":             []byte(`{"result":{"data":[]}}`),
		"cPanel says no":        []byte(`{"result":{"data":null,"status":0,"errors":["You do not have the feature \"forwarders\"."]}}`),
		"another domain":        forwards("a@fixture.test", "x@a.example", "a@other.test", "x@a.example"),
		"the wrong way round":   forwards("x@a.example", "a@fixture.test"),
		"a domain below":        forwards("a@sub.fixture.test", "x@a.example"),
		"no name":               forwards("@fixture.test", "x@a.example"),
		"no address":            forwards("*", "x@a.example"),
		"a control character":   forwards("a\x07b@fixture.test", "x@a.example"),
		"a name without an end": forwards(strings.Repeat("a", 255)+"@fixture.test", "x@a.example"),
		"a number":              []byte(`{"result":{"status":1,"data":[{"dest":"a@fixture.test","forward":7}]}}`),
		"too many":              forwards(append(many, "b@fixture.test", "x@a.example")...),
		"too long":              append(forwards(), strings.Repeat(" ", MaxOutput)...),
		"too many in all":       forwards(append(full, "one@fixture.test", "fixtureacct")...),
	} {
		if got, err := ParseForwarders(out, "fixture.test"); err != ErrOutput || got != nil {
			t.Errorf("%s: %v %v", name, got, err)
		}
	}
}

// One forwarder with too many says so and hides no other, whether they are on
// one line or on several. What it has beyond the bound costs nothing.
func TestOneForwarderWithTooMany(t *testing.T) {
	var each []string
	for i := range MaxDestinationsOf + 1 {
		each = append(each, fmt.Sprintf("p%03d@a.example", i))
	}
	lines := []string{"team@fixture.test", "t@a.example"}
	for _, to := range each {
		lines = append(lines, "crowd@fixture.test", to)
	}
	long := strings.Join(each, ",")
	for name, out := range map[string][]byte{
		"on several lines": forwards(lines...),
		"on one line":      forwards("crowd@fixture.test", long, "team@fixture.test", "t@a.example"),
		"on long lines":    forwards(append(slices.Repeat([]string{"crowd@fixture.test", long}, MaxForwards-1), "team@fixture.test", "t@a.example")...),
	} {
		got, err := ParseForwarders(out, "fixture.test")
		if err != nil || len(got) != 2 || got[0].Name != "crowd" || got[0].Kind != ForwardMany || len(got[0].To) != MaxDestinationsOf || got[0].To[0] != each[0] ||
			got[1].Name != "team" || got[1].Kind != "" || len(got[1].To) != 1 {
			t.Errorf("%s: %+v %v", name, got, err)
		}
	}
	// As many as may be are no such one, and what is known of it stays.
	for text, want := range map[string]string{strings.Join(each[1:], ","): "", "|/home/u/bin/ticket," + long: ForwardProgram, "fixtureacct," + long: ForwardUser} {
		if got, err := ParseForwarders(forwards("crowd@fixture.test", text), "fixture.test"); err != nil || len(got) != 1 || got[0].Kind != want {
			t.Errorf("%.30s: %+v %v", text, got, err)
		}
	}
}

func TestDefaultAddress(t *testing.T) {
	row := func(domain, address string) map[string]string {
		return map[string]string{"domain": domain, "defaultaddress": address}
	}
	for text, want := range map[string]string{"fixtureacct": "[] user", ":fail: No such person at this address": "[] fail", `":blackhole:"`: "[] blackhole", "Info@fixture.test": "[info@fixture.test] ", "|/home/u/s3cret": "[] program"} {
		if got, err := ParseDefaultAddress(uapiAnswer(row("Fixture.test", text)), "fixture.test"); err != nil || got.Name != "" || fmt.Sprint(got.To)+" "+got.Kind != want {
			t.Errorf("%s: %+v %v", text, got, err)
		}
	}
	for name, out := range map[string][]byte{
		"another domain": uapiAnswer(row("other.test", "info@other.test")),
		"two":            uapiAnswer(row("fixture.test", "a@fixture.test"), row("fixture.test", "b@fixture.test")),
		"cPanel says no": []byte(`{"result":{"data":null,"status":0}}`),
		// None of these says that the mail is refused.
		"no line":         uapiAnswer(),
		"no address":      uapiAnswer(row("fixture.test", "")),
		"a blank address": uapiAnswer(row("fixture.test", " ")),
		"another field":   uapiAnswer(map[string]string{"domain": "fixture.test", "default": "info@fixture.test"}),
		"too many":        uapiAnswer(row("fixture.test", strings.Repeat("x@a.example,", MaxDestinationsOf)+"x@a.example")),
	} {
		if got, err := ParseDefaultAddress(out, "fixture.test"); err != ErrOutput || got.To != nil || got.Kind != "" {
			t.Errorf("%s: %+v %v", name, got, err)
		}
	}
}

func TestWhatElseHandlesMail(t *testing.T) {
	if got, err := ParseDomainForwarder(forwards("fixture.test", "Other.test"), "fixture.test"); err != nil || got != "other.test" {
		t.Error(got, err)
	}
	if got, err := ParseDomainForwarder(forwards(), "fixture.test"); err != nil || got != "" {
		t.Error(got, err)
	}
	for name, out := range map[string][]byte{"another domain": forwards("other.test", "fixture.test"), "no domain": forwards("fixture.test", "a shell;id"), "an IP address": forwards("fixture.test", "192.0.2.7"), "two": forwards("fixture.test", "a.test", "fixture.test", "b.test"), "nothing": nil} {
		if got, err := ParseDomainForwarder(out, "fixture.test"); err != ErrOutput || got != "" {
			t.Errorf("%s: %s %v", name, got, err)
		}
	}
	for field, parse := range map[string]func([]byte, string) ([]string, error){"email": ParseAutoresponders, "list": ParseMailingLists} {
		row := func(address string) map[string]string {
			return map[string]string{field: address, "subject": "I am away"}
		}
		if got, err := parse(uapiAnswer(row("Sales@fixture.test"), row("info@fixture.test"), row("info@fixture.test")), "fixture.test"); err != nil || fmt.Sprint(got) != "[info sales]" {
			t.Error(got, err)
		}
		if got, err := parse(uapiAnswer(), "fixture.test"); err != nil || len(got) != 0 {
			t.Error(got, err)
		}
		for name, out := range map[string][]byte{"another domain": uapiAnswer(row("info@fixture.test"), row("info@other.test")), "another field": uapiAnswer(map[string]string{"name": "info@fixture.test"}), "nothing": nil} {
			if got, err := parse(out, "fixture.test"); err != ErrOutput || got != nil {
				t.Errorf("%s: %v %v", name, got, err)
			}
		}
	}
}
