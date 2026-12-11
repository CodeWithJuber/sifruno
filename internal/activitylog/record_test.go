package activitylog

import (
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

func TestFailed(t *testing.T) {
	for status, want := range map[int]bool{200: false, 204: false, 302: false, 400: true, 401: true, 403: true, 409: true, 500: true, 503: true} {
		if (Entry{Status: status}).Failed() != want {
			t.Errorf("%d", status)
		}
	}
}
