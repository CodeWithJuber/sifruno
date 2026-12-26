package activitylog

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestCleanID(t *testing.T) {
	for in, want := range map[string]string{
		"0123456789abcdef0123456789abcdef": "0123456789abcdef0123456789abcdef",
		"bakery":                           "bakery",
		"shop_db":                          "shop_db",
		"":                                 "",
		"a/b":                              "",
		"a b":                              "",
		"../etc":                           "",
		"sfr_AbCdEf0123":                   "",
		"SFR_abc":                          "",
		strings.Repeat("a", 129):           "",
		strings.Repeat("a", 128):           strings.Repeat("a", 128),
		"naïve":                            "",
	} {
		if got := CleanID(in); got != want {
			t.Errorf("CleanID(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestCleanBoundsAnEntry(t *testing.T) {
	at := time.Date(2026, 12, 11, 14, 0, 0, 123456789, time.FixedZone("x", 3600))
	ids := map[string]string{"account_id": "abc", "path": "a/b", "bad name": "x"}
	for i := 0; i < 20; i++ {
		ids[strings.Repeat("k", i+1)] = "v"
	}
	e := Clean(Entry{At: at, Actor: "customer:x\n" + strings.Repeat("é", 300), Operation: "op", Method: "POST", Route: "/r", IDs: ids, Status: 200})
	if e.At.Location() != time.UTC || e.At.Nanosecond() != 123000000 {
		t.Fatalf("time %v", e.At)
	}
	if strings.Contains(e.Actor, "\n") || len(e.Actor) > maxActor || !strings.HasPrefix(e.Actor, "customer:x") {
		t.Fatalf("actor %q", e.Actor)
	}
	if len(e.IDs) > maxIDs || e.IDs["path"] != "" || e.IDs["bad name"] != "" {
		t.Fatalf("ids %v", e.IDs)
	}
}

// Only an internet address is kept as one, in one form, and it is part of
// what makes two sign-ins the same.
func TestAddress(t *testing.T) {
	for in, want := range map[string]string{
		"203.0.113.9": "203.0.113.9", "::ffff:203.0.113.9": "203.0.113.9", "2001:DB8::1": "2001:db8::1", "fe80::1%eth0": "fe80::1",
		"": "", "203.0.113.9:443": "", "host.example.com": "", "1.2.3.4\n": "",
	} {
		e := Clean(Entry{Seq: 1, At: time.Now(), Actor: "a", Operation: "op", Method: "POST", Route: "/r", Status: 200, Address: in})
		if e.Address != want || !valid(e) {
			t.Errorf("address %q kept as %q, want %q", in, e.Address, want)
		}
		raw, _ := json.Marshal(e)
		if want == "" && strings.Contains(string(raw), "address") {
			t.Errorf("a line without an address: %s", raw)
		}
	}
	a := Entry{Actor: "a", Operation: "op", Status: 200, Address: "203.0.113.9"}
	b := a
	if b.Address = "203.0.113.10"; same(a, b) || !same(a, a) {
		t.Error("two addresses count as one sign-in")
	}
	if valid(Entry{Seq: 1, At: time.Now(), Actor: "a", Operation: "op", Method: "POST", Route: "/r", Status: 200, Address: "nowhere"}) {
		t.Error("a line with a made-up address is read")
	}
}

func TestFailed(t *testing.T) {
	for status, want := range map[int]bool{200: false, 204: false, 302: false, 400: true, 401: true, 403: true, 409: true, 500: true, 503: true} {
		if (Entry{Status: status}).Failed() != want {
			t.Errorf("%d", status)
		}
	}
}

func TestCleanVariantAndStoreFields(t *testing.T) {
	for in, want := range map[string]string{"suspended": "suspended", "active": "active", "re-run": "re-run", "": "",
		"Suspended": "", "a b": "", strings.Repeat("a", 33): "", "sfr-x": "sfr-x"} {
		if got := CleanVariant(in); got != want {
			t.Errorf("CleanVariant(%q) = %q, want %q", in, got, want)
		}
	}
	when := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	got := Clean(Entry{At: when, Actor: "a", Operation: "o", Method: "POST", Route: "/r", Status: 200, Variant: "BAD", Count: 9, Since: when, Skipped: 4})
	if got.Variant != "" || got.Count != 0 || !got.Since.IsZero() || got.Skipped != 0 {
		t.Fatalf("Clean kept what the store sets: %+v", got)
	}
	ok := Entry{Seq: 1, At: when, Actor: "a", Operation: "o", Method: "POST", Route: "/r", Status: 200}
	for name, e := range map[string]func(Entry) Entry{
		"count 1":         func(e Entry) Entry { e.Count = 1; return e },
		"count negative":  func(e Entry) Entry { e.Count = -2; return e },
		"since alone":     func(e Entry) Entry { e.Since = when; return e },
		"since after at":  func(e Entry) Entry { e.Count, e.Since = 2, when.Add(time.Second); return e },
		"skipped below 0": func(e Entry) Entry { e.Skipped = -1; return e },
		"bad variant":     func(e Entry) Entry { e.Variant = "Not One"; return e },
	} {
		if valid(e(ok)) {
			t.Errorf("%s read as valid", name)
		}
	}
	run := ok
	run.Count, run.Since, run.Skipped, run.Variant = 3, when.Add(-time.Minute), 2, "suspended"
	if !valid(ok) || !valid(run) {
		t.Fatal("a good entry read as damaged")
	}
	if run.Times() != 3 || ok.Times() != 1 || !run.First().Equal(when.Add(-time.Minute)) || !ok.First().Equal(when) {
		t.Fatal("Times or First")
	}
}

// Which admin or token made a change is kept beside the actor, bounded, and
// two of them are not one repeat. No part of a token is kept, and a line
// written before these fields still reads.
func TestWhichAdminOrTokenIsKept(t *testing.T) {
	at := time.Date(2026, 12, 25, 9, 0, 0, 0, time.UTC)
	base := Entry{Seq: 1, At: at, Actor: "local-operator", Operation: "op", Method: "POST", Route: "/r", Status: 200}
	full := base
	full.Admin, full.AccessKey, full.TokenID, full.TokenName = "root", true, "0123456789abcdef0123456789abcdef", "Billing for\nshop "+strings.Repeat("é", 200)
	got := Clean(full)
	if got.Admin != "root" || !got.AccessKey || got.TokenID != full.TokenID || !strings.HasPrefix(got.TokenName, "Billing forshop ") || len(got.TokenName) > maxTokenName || !valid(got) {
		t.Fatalf("kept %+v", got)
	}
	bad := base
	bad.Admin, bad.TokenID, bad.TokenName = "a b", "sfr_AbCdEf", "old sfr_AbCdEf"
	if got = Clean(bad); got.Admin != "" || got.TokenID != "" || got.TokenName != "" {
		t.Fatalf("kept %+v", got)
	}
	if valid(bad) {
		t.Fatal("a line with a token's prefix reads as sound")
	}
	for name, change := range map[string]func(*Entry){
		"admin":      func(e *Entry) { e.Admin = "second" },
		"access key": func(e *Entry) { e.AccessKey = true },
		"token":      func(e *Entry) { e.TokenID = "f" },
		"token name": func(e *Entry) { e.TokenName = "Other" },
	} {
		other := base
		change(&other)
		if same(base, other) {
			t.Errorf("%s: folded into one line", name)
		}
	}
	var old Entry
	dec := json.NewDecoder(strings.NewReader(`{"seq":1,"at":"2026-12-25T09:00:00Z","actor":"local-operator","operation":"op","method":"POST","route":"/r","status":200}`))
	dec.DisallowUnknownFields()
	err := dec.Decode(&old)
	if old, ok := fromLine(old); err != nil || !ok || !valid(old) || !same(old, base) {
		t.Fatalf("an older line: %+v %v", old, err)
	}
}
