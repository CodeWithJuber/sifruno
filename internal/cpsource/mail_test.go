package cpsource

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
)

// Hashes of the test password "Winter-boats-41 sing", made by crypt(3).
// Stalwart 1.3.2 and 1.4.0 signed in with the password for each of usable, and
// refused a wrong one and the hash's text. For most of the others they made a
// mailbox whose password was that text.
const sha512 = "$6$Ab3dEf6hIj9kLm2n$qyKxFkNa3JHr8.CCOQQc/RHeKnd5mqbnsbp2NmrZhAnlRc6xFW1nh5LQiTerS9Xk4lxTqfj4oPrC6/BntMR621"

var usable = map[string]string{
	"SHA-512":                     sha512,
	"SHA-512, a short salt":       "$6$Ab3dEf6h$KP6acm54hTGV5jldjh3HQ.GiT3OAnge5I2HfISaiLfnnqdEjOV7/.qbJ8P56sIbsewxrlbX2wWJ7U9BKK37fc/",
	"SHA-512, 10,000 rounds":      "$6$rounds=10000$Ab3dEf6hIj9kLm2n$TrJZ084xWhfCnMcb.tn3PTB98ZChPffEQakTNTvKmw2MeYVT0ujSsLQy4saJI.bSi6utyXoA84PLCjWwnfRum.",
	"SHA-512, 1,000,000 rounds":   "$6$rounds=1000000$Ab3dEf6hIj9kLm2n$e6v81H6FQn87pUx9x8AeDp2lD6yl/sNjhUquaeIkorgjdh5.BUQ3rCrALodPAxAEPuE/R/UhZvTxu6Ez0ZLf2.",
	"SHA-256":                     "$5$Ab3dEf6hIj9kLm2n$pdzWtGKrprAPa1QMMCkMCpsx9xzPjN3xl83yQ/LaWHD",
	"MD5":                         "$1$Ab3dEf6h$IiFNyovavf/SlRlM4KkUd0",
	"bcrypt 2y":                   "$2y$05$abcdefghijklmnopqrstuuIBpRxq0ejWNVFtFBa76.yAXvOPfFHq6",
	"bcrypt 2a, the highest cost": "$2a$12$abcdefghijklmnopqrstuu3mx.XSLMOCeKlfMlkl4RBkh..f3clAG",
	"bcrypt 2b":                   "$2b$05$abcdefghijklmnopqrstuuIBpRxq0ejWNVFtFBa76.yAXvOPfFHq6",
}

func unusable() map[string]string {
	digest := sha512[strings.LastIndexByte(sha512, '$')+1:]
	return map[string]string{
		"nothing":                       "",
		"yescrypt":                      "$y$j9T$Ab3dEf6hIj9kLm2n$at4BWGh5SfRj6yqiLb2tCQ25g5XfDU.Kk8wggUnXAg1",
		"DES":                           "abB9lMF9aeHyw",
		"BSDi":                          "_J9..rasm8xAmh.yzQ/I",
		"bcrypt 2x":                     "$2x$05$abcdefghijklmnopqrstuuIBpRxq0ejWNVFtFBa76.yAXvOPfFHq6",
		"bcrypt, a higher cost":         "$2y$14$abcdefghijklmnopqrstuu24YA2qEu0PrmtDcXhT4k4KAdogfz6Ya",
		"bcrypt, cut":                   usable["bcrypt 2y"][:59],
		"SHA-512, too many rounds":      "$6$rounds=5000000$Ab3dEf6hIj9kLm2n$dKTlTHdFSlpYHb9B2eascbnoYE4mKomlorIpMu7VxPb8d2zh01CwXPPRmMHmsTfTfE/v7t3A0jmohyXpQ22G00",
		"SHA-512, one round too many":   "$6$rounds=1000001$Ab3dEf6hIj9kLm2n$" + digest,
		"SHA-512, too few rounds":       "$6$rounds=999$Ab3dEf6hIj9kLm2n$" + digest,
		"SHA-512, rounds without end":   "$6$rounds=999999999$Ab3dEf6hIj9kLm2n$" + digest,
		"SHA-512, rounds past an int":   "$6$rounds=99999999999999999999$Ab3dEf6hIj9kLm2n$" + digest,
		"SHA-512, rounds that are none": "$6$rounds=$Ab3dEf6hIj9kLm2n$" + digest,
		"SHA-512, cut by one":           sha512[:len(sha512)-1],
		"SHA-512, cut by ten":           sha512[:len(sha512)-10],
		"SHA-512, one too long":         sha512 + "a",
		"SHA-512, a wrong character":    sha512[:len(sha512)-1] + "!",
		"SHA-512, no salt":              "$6$$" + digest,
		"SHA-512, too long a salt":      "$6$Ab3dEf6hIj9kLm2nX$" + digest,
		"only the start":                "$6$",
		"locked":                        "!" + sha512,
		"locked twice":                  "!!" + sha512,
		"starred":                       "*" + sha512,
		"locked, no password":           "!!",
		"no login":                      "*LK*",
		"a scheme in braces":            "{CRYPT}" + sha512,
		"plain text in braces":          "{PLAIN}Winter-boats-41 sing",
		"another scheme":                "$7$abc$defghijkl",
		"the password itself":           "Winter-boats-41 sing",
		"a line end behind it":          sha512 + "\n",
		"a line behind it":              sha512 + "\nx",
		"a space before it":             " " + sha512,
	}
}

func TestPasswordHashesTakenOver(t *testing.T) {
	for name, text := range usable {
		if h, ok := passwordHash(text); !ok || h.Text() != text {
			t.Errorf("%s was refused", name)
		}
	}
	for name, text := range unusable() {
		if h, ok := passwordHash(text); ok || h.Text() != "" {
			t.Errorf("%s was taken", name)
		}
	}
}

func TestMailShadow(t *testing.T) {
	file := "info:" + sha512 + ":20812::::::\n" +
		"sales:!!" + sha512 + ":20812::::::\r\n" +
		"twice:" + sha512 + ":1::::::\ntwice:!" + sha512 + ":1::::::\n" +
		"again:" + sha512 + ":1::::::\nagain:" + usable["MD5"] + ":1::::::\n" +
		"no colon at all\n\n" +
		"short:" + usable["bcrypt 2y"] + "\r\n" +
		"last:" + usable["SHA-256"] + ":20812"
	hashes, err := ParseMailShadow([]byte(file))
	if err != nil || len(hashes) != 3 || hashes["info"].Text() != sha512 || hashes["short"].Text() != usable["bcrypt 2y"] || hashes["last"].Text() != usable["SHA-256"] {
		t.Fatalf("%d hashes, %v", len(hashes), err)
	}
	if hashes, err = ParseMailShadow(nil); err != nil || len(hashes) != 0 {
		t.Fatal(hashes, err)
	}
	// head prints one byte past the bound, and the last line is cut then.
	if hashes, err = ParseMailShadow([]byte(strings.Repeat("x", maxMailShadow-len(file)-1) + "\n" + file)); err != nil || len(hashes) != 3 {
		t.Fatal(len(hashes), err)
	}
	if hashes, err = ParseMailShadow([]byte(strings.Repeat("x", maxMailShadow-len(file)) + "\n" + file)); err != ErrOutput || hashes != nil {
		t.Fatal(len(hashes), err)
	}
}

// What a hash is printed or marshalled in does not hold it.
func TestPasswordHashIsNotPrinted(t *testing.T) {
	h, _ := passwordHash(sha512)
	raw, err := json.Marshal(map[string]PasswordHash{"info": h})
	if err != nil {
		t.Fatal(err)
	}
	printed := string(raw)
	for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%q", "%x", "%X", "%d"} {
		printed += fmt.Sprintf(verb, h) + fmt.Sprintf(verb, &h) + fmt.Sprintf(verb, map[string]PasswordHash{"info": h}) + fmt.Sprintf(verb, struct{ Hash PasswordHash }{h})
	}
	if strings.Contains(printed, "Ab3dEf6h") || strings.Contains(printed, fmt.Sprintf("%x", "Ab3dEf6h")) || strings.Contains(printed, fmt.Sprintf("%X", "Ab3dEf6h")) {
		t.Fatal("the hash was printed: ", printed)
	}
}

func TestMailCommands(t *testing.T) {
	list, err1 := MailboxesCommand("fixtureacct")
	shadow, err2 := MailShadowCommand("fixtureacct", "/home2/fixtureacct", "fixture.test")
	forms, err3 := MailFormsCommand("fixtureacct", "/home2/fixtureacct", "fixture.test")
	if err1 != nil || err2 != nil || err3 != nil ||
		list != "/usr/local/cpanel/bin/uapi --output=json --user=fixtureacct Email list_pops_with_disk" ||
		shadow != "/usr/sbin/runuser -u fixtureacct -- /usr/bin/head -c 1048577 /home2/fixtureacct/etc/fixture.test/shadow" ||
		forms != "/usr/sbin/runuser -u fixtureacct -- /usr/bin/find /home2/fixtureacct/mail/fixture.test -mindepth 2 -maxdepth 2 -type d '(' -name cur -o -name storage ')' -print0" {
		t.Fatalf("%q %q %q %v %v %v", list, shadow, forms, err1, err2, err3)
	}
	for name, in := range map[string][3]string{
		"root":                  {"root;id", "/home/root;id", "fixture.test"},
		"a flag for a user":     {"-u", "/home/-u", "fixture.test"},
		"another account":       {"fixtureacct", "/home/otheracct", "fixture.test"},
		"a home that climbs":    {"fixtureacct", "/home/../root/fixtureacct", "fixture.test"},
		"a home with a space":   {"fixtureacct", "/home/a b/fixtureacct", "fixture.test"},
		"a domain that climbs":  {"fixtureacct", "/home/fixtureacct", "../../root"},
		"a domain with a shell": {"fixtureacct", "/home/fixtureacct", "fixture.test;id"},
		"no domain":             {"fixtureacct", "/home/fixtureacct", ""},
	} {
		_, err1 := MailShadowCommand(in[0], in[1], in[2])
		_, err2 := MailFormsCommand(in[0], in[1], in[2])
		if err1 == nil || err2 == nil {
			t.Errorf("%s was taken", name)
		}
	}
	if _, err := MailboxesCommand("root;id"); err == nil {
		t.Error("a user with a shell in it was taken")
	}
}

func TestOwnerOfADomain(t *testing.T) {
	answer := func(user, home string) []byte {
		return []byte(`{"metadata":{"version":1,"command":"domainuserdata","result":1,"reason":"OK"},"data":{"userdata":{"user":"` + user + `","homedir":"` + home + `","documentroot":"/elsewhere","servername":"shop.main.test"}}}`)
	}
	// An added domain's virtual host has another name and another folder.
	user, home, err := ParseOwner(answer("fixtureacct", "/home2/fixtureacct"))
	if err != nil || user != "fixtureacct" || home != "/home2/fixtureacct" {
		t.Fatal(user, home, err)
	}
	if user, _, err = ParseOwner([]byte(`{"data":{"userdata":{"user":"fixtureacct","homedir":"/home/fixtureacct"}}}`)); err != nil || user != "fixtureacct" {
		t.Fatal(user, err)
	}
	for name, out := range map[string][]byte{
		"cPanel says no": []byte(`{"metadata":{"result":0,"reason":"The domain is not on this server."},"data":{}}`),
		"nothing in it":  []byte(`{"metadata":{"result":1},"data":{"userdata":{}}}`),
	} {
		if _, _, err := ParseOwner(out); err != ErrNoDomain {
			t.Errorf("%s: %v", name, err)
		}
	}
	for name, out := range map[string][]byte{"not JSON": []byte("Segmentation fault"), "another's home": answer("fixtureacct", "/home/otheracct"), "root": answer("root", "/root/../root"), "a shell": answer("a;id", "/home/a;id")} {
		if _, _, err := ParseOwner(out); err != ErrOutput {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// The answer is as cPanel's reference shows it, where a number is sometimes
// text.
func TestMailboxesOfAnAccount(t *testing.T) {
	entry := func(email, quota, used, suspended string) string {
		return `{"txtdiskquota":"unlimited","_diskused":` + used + `,"_diskquota":` + quota + `,"login":"x","email":"` + email + `","humandiskused":"483` + "\u00a0" + `bytes","suspended_login":` + suspended + `,"suspended_incoming":0}`
	}
	answer := func(entries ...string) []byte {
		return []byte(`{"apiversion":3,"func":"list_pops_with_disk","module":"Email","result":{"data":[` + strings.Join(entries, ",") + `],"errors":null,"messages":null,"metadata":{"transformed":1},"status":1,"warnings":null}}`)
	}
	boxes, own, err := ParseMailboxes(answer(
		entry("Main Account", "0", `"4096"`, "0"),
		entry("info@fixture.test", "1073741824", `"483"`, "0"),
		entry("a+b@Fixture.test", `"0"`, "1.5e+9", `"1"`),
		entry("shop@shop2.test", `"unlimited"`, "null", "0")))
	want := []Mailbox{{"info", "fixture.test", 1 << 30, 483, false}, {"a+b", "fixture.test", 0, 1500000000, true}, {"shop", "shop2.test", 0, 0, false}}
	if err != nil || own != 4096 || fmt.Sprint(boxes) != fmt.Sprint(want) {
		t.Fatal(boxes, own, err)
	}
	if boxes, own, err = ParseMailboxes(answer()); err != nil || len(boxes) != 0 || own != 0 {
		t.Fatal(boxes, own, err)
	}
	var refused *MailError
	if _, _, err = ParseMailboxes([]byte(`{"result":{"data":null,"errors":["You do not have the feature \"popaccts\".\u001b[0m"],"status":0}}`)); !errors.As(err, &refused) || refused.Reason != `You do not have the feature "popaccts".[0m` {
		t.Fatal(err)
	}
	if _, _, err = ParseMailboxes(answer(strings.Split(strings.Repeat(entry("Main Account", "0", "0", "0")+"|", MaxMailboxes+1), "|")[:MaxMailboxes+1]...)); err != ErrTooManyMailboxes {
		t.Fatal(err)
	}
	for name, out := range map[string][]byte{
		"not JSON": []byte("No such user"), "no status": []byte(`{"result":{"data":[]}}`), "nothing": nil,
		"a size below none": answer(entry("info@fixture.test", "0", "-1", "0")),
		"a size in words":   answer(entry("info@fixture.test", "0", `"many"`, "0")),
		"no number":         answer(entry("info@fixture.test", "0", `"NaN"`, "0")),
		"no domain":         answer(entry("info@", "0", "0", "0")),
		"no name":           answer(entry("@fixture.test", "0", "0", "0")),
		"one twice":         answer(entry("info@fixture.test", "0", "0", "0"), entry("info@fixture.test", "0", "0", "0")),
	} {
		if _, _, err := ParseMailboxes(out); err != ErrOutput {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestMailForms(t *testing.T) {
	at := "/home/fixtureacct/mail/fixture.test/"
	maildir, mdbox := ParseMailForms([]byte(at+"info/cur\x00"+at+"old/storage\x00"+at+"both/cur\x00"+at+"both/storage\x00"+at+"a\nb/cur\x00/elsewhere/x/cur\x00"), "/home/fixtureacct", "fixture.test")
	if !maildir["info"] || mdbox["info"] || maildir["old"] || !mdbox["old"] || !maildir["both"] || !mdbox["both"] || !maildir["a\nb"] || maildir["x"] {
		t.Fatal(maildir, mdbox)
	}
}

// An answer that the panel hands on has to be about the domain in question:
// its virtual host has it as its name or among its aliases.
func TestOwnerOfADomainSomebodyElseAskedFor(t *testing.T) {
	answer := func(name, aliases string) []byte {
		return []byte(`{"metadata":{"result":1},"data":{"userdata":{"user":"fixtureacct","homedir":"/home/fixtureacct","servername":"` + name + `","serveralias":"` + aliases + `"}}}`)
	}
	for _, out := range [][]byte{answer("fixture.test", "www.fixture.test"), answer("fixture.main.test", "www.fixture.main.test fixture.test www.fixture.test")} {
		if user, home, err := ParseOwnerOf(out, "fixture.test"); err != nil || user != "fixtureacct" || home != "/home/fixtureacct" {
			t.Error(user, home, err)
		}
	}
	for name, out := range map[string][]byte{"another": answer("other.test", "www.other.test"), "one that ends like it": answer("my-fixture.test", "a.fixture.test"), "none": answer("", "")} {
		if user, _, err := ParseOwnerOf(out, "fixture.test"); err != ErrOutput || user != "" {
			t.Errorf("%s: %s %v", name, user, err)
		}
	}
	if _, _, err := ParseOwnerOf([]byte(`{"metadata":{"result":0},"data":{}}`), "fixture.test"); err != ErrNoDomain {
		t.Error(err)
	}
}
