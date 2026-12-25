package main

import (
	"flag"
	"os"
	"strings"
	"testing"
)

func TestPublicAddressForSetupLinks(t *testing.T) {
	for _, tc := range []struct{ host, listen, want string }{
		{"panel.example.com", "0.0.0.0:2083", "https://panel.example.com:2083"},
		{"panel.example.com", "0.0.0.0:443", "https://panel.example.com"},
		{"panel.example.com", ":443", "https://panel.example.com"},
		{"2001:db8::1", "[::]:2083", "https://[2001:db8::1]:2083"},
		{"panel.example.com", "not an address", "https://panel.example.com"},
	} {
		if got := publicAddress(tc.host, tc.listen); got != tc.want {
			t.Errorf("publicAddress(%q, %q) = %q, want %q", tc.host, tc.listen, got, tc.want)
		}
	}
}

// A server installed without its own name servers hosts no DNS zone: the
// options' defaults are not its names, and one of the two is not enough.
func TestZoneNameserversOnlyWhenBothWereGiven(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want string
	}{
		{nil, ""},
		{[]string{"--dns-ns1", "ns1.example.com"}, ""},
		{[]string{"--dns-ns2", "ns2.example.com"}, ""},
		{[]string{"--dns-ns1", "ns1.example.com", "--dns-ns2", "ns2.example.com"}, "ns1.example.com ns2.example.com"},
	} {
		flags := flag.NewFlagSet("sifruno", flag.ContinueOnError)
		ns1, ns2 := flags.String("dns-ns1", "ns1.default.test", ""), flags.String("dns-ns2", "ns2.default.test", "")
		if err := flags.Parse(tc.args); err != nil {
			t.Fatal(err)
		}
		given := map[string]bool{}
		flags.Visit(func(f *flag.Flag) { given[f.Name] = true })
		if got := zoneNameservers(given, *ns1, *ns2); got == nil || strings.Join(got, " ") != tc.want {
			t.Errorf("%q: %q, want %q", tc.args, got, tc.want)
		}
	}
	// The panel gets this list, and the frozen WHM API keeps the defaults.
	source, err := os.ReadFile("main.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, wired := range []string{"DNSNameservers: zoneNameservers(given, *dnsNS1, *dnsNS2)", "whmServer.SetDNSDefaults(*dnsNS1, *dnsNS2, *dnsIP)"} {
		if !strings.Contains(string(source), wired) {
			t.Errorf("main.go does not hold %q", wired)
		}
	}
}

// Passkeys work at the panel's names on the HTTPS port; with the panel's
// self-signed certificate, at the names Let's Encrypt is asked for only,
// and only while its certificate is in place.
func TestPasskeyOriginsAndTrust(t *testing.T) {
	hosts := []string{"panel.example.com", "panel.test", "203.0.113.10"}
	if got := passkeyOrigins(hosts, nil, false, "0.0.0.0:8443"); len(got) != 3 || got[0] != "https://panel.example.com:8443" || got[1] != "https://panel.test:8443" {
		t.Fatalf("operator certificate: %q", got)
	}
	if got := passkeyOrigins(hosts, []string{"panel.example.com"}, true, "0.0.0.0:443"); len(got) != 1 || got[0] != "https://panel.example.com" {
		t.Fatalf("Let's Encrypt names: %q", got)
	}
	if !passkeyCertificateTrusted(false, nil)() {
		t.Fatal("the operator's certificate must count as trusted")
	}
	if passkeyCertificateTrusted(true, nil)() {
		t.Fatal("a self-signed certificate without Let's Encrypt's must not count as trusted")
	}
}
