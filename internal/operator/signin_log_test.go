package operator

import (
	"net/netip"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
)

// panelFilterLine is the heart of fail2ban's sifruno-panel filter
// (internal/hostaccounts/security.go, panelFilter) after its syslog prefix.
var panelFilterLine = regexp.MustCompile(`^Sign-in failed at \S+ from (\S+)\s*$`)

func TestFailedSignInsAreLoggedWithTimeAndAddressOnly(t *testing.T) {
	m, local, key := fixture(t)
	now := time.Unix(1_800_000_000, 0)
	m.now = func() time.Time { return now }
	secret, _ := setUpAdmin(t, m, local, key, now)
	remote := Remote(local, []string{"panel.example.com"})
	var mu sync.Mutex
	var lines []string
	take := func() []string {
		mu.Lock()
		defer mu.Unlock()
		out := lines
		lines = nil
		return out
	}

	// Before LogFailedSignIns nothing is written, and nothing breaks.
	if w := remoteAt(remote, "panel.example.com", "POST", "/api/v1/session/login", adminLoginBody("admin", "wrong password here", "123456"), nil, ""); w.Code != 401 {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	m.LogFailedSignIns(func(line string) { mu.Lock(); lines = append(lines, line); mu.Unlock() })

	w := remoteAt(remote, "panel.example.com", "POST", "/api/v1/session/login", adminLoginBody("admin", "a wrong password 42", "123456"), nil, "")
	got := take()
	if w.Code != 401 || len(got) != 1 || got[0] != "Sign-in failed at 2027-01-15T08:00:00Z from 198.51.100.7" {
		t.Fatalf("%d %q", w.Code, got)
	}
	if m := panelFilterLine.FindStringSubmatch(got[0]); m == nil || m[1] != "198.51.100.7" {
		t.Fatalf("the filter does not match %q", got[0])
	}
	for _, secretWord := range []string{"admin", "wrong", "42", "123456"} {
		if strings.Contains(got[0], secretWord) {
			t.Fatalf("%q names %q", got[0], secretWord)
		}
	}

	// A wrong access key on the server itself: loopback, which fail2ban
	// never blocks, but the line is the same.
	if w = opRequest(local, "POST", "/api/v1/session/login", `{"access_key":"not-the-key"}`, nil, ""); w.Code != 401 {
		t.Fatalf("%d", w.Code)
	}
	if got = take(); len(got) != 1 || !strings.HasSuffix(got[0], " from 127.0.0.1") {
		t.Fatalf("%q", got)
	}

	// A bad request and a sign-in that works write nothing.
	if w = opRequest(local, "POST", "/api/v1/session/login", `{"access_key":"x","username":"admin"}`, nil, ""); w.Code != 400 {
		t.Fatalf("%d", w.Code)
	}
	now = now.Add(time.Minute)
	if w = remoteAt(remote, "panel.example.com", "POST", "/api/v1/session/login", adminLoginBody("admin", "a long enough password", codeAt(t, secret, now)), nil, ""); w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	if got = take(); len(got) != 0 {
		t.Fatalf("%q", got)
	}

	// A passkey answer for a ceremony that expired is refused with 409, not
	// 401: it says nothing of the passkey, and is not counted.
	if w = remoteAt(remote, "panel.example.com", "POST", "/api/v1/session/passkey-login/finish", `{"token":"x","credential":{}}`, nil, ""); w.Code == 401 {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	if got = take(); len(got) != 0 {
		t.Fatalf("%q", got)
	}
}

func TestSignInFailedLineIsIPv4OrIPv6AsGiven(t *testing.T) {
	at := time.Date(2027, 1, 1, 10, 0, 0, 0, time.FixedZone("x", 3600))
	if got := SignInFailedLine(at, netip.MustParseAddr("192.0.2.9")); got != "Sign-in failed at 2027-01-01T09:00:00Z from 192.0.2.9" {
		t.Fatal(got)
	}
	if got := SignInFailedLine(at, netip.MustParseAddr("2001:db8::9")); !panelFilterLine.MatchString(got) {
		t.Fatal(got)
	}
}
