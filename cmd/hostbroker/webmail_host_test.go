package main

import (
	"bytes"
	"context"
	"testing"

	"sifruno/internal/hostaccounts"
)

func brokerWithWebmailHost(value string, web bool) (int, *hostaccounts.WebOptions, string) {
	args := []string{"--state", "/private/state", "--socket", "/private/socket", "--homes", "/srv/managed", "--controller-uid", "2000", "--webmail-host", value}
	if web {
		args = append(args, "--web-user", "nobody")
	}
	var out, errs bytes.Buffer
	var got *hostaccounts.WebOptions
	code := runWithPreviewServices(args, &out, &errs, func(context.Context) hostaccounts.HostPolicyReport {
		return hostaccounts.HostPolicyReport{}
	}, func(context.Context, hostaccounts.BrokerOptions) hostaccounts.BrokerAdmissionReport {
		return hostaccounts.BrokerAdmissionReport{}
	}, func(_ context.Context, _ hostaccounts.BrokerOptions, on features) error {
		got = on.web
		return nil
	})
	return code, got, errs.String()
}

func TestWebmailHostReachesTheWebOperation(t *testing.T) {
	code, web, errs := brokerWithWebmailHost("mail.example.org", true)
	if code != 0 || web == nil || web.WebmailHost != "mail.example.org" || len(web.PanelHosts) != 0 || errs != "" {
		t.Fatalf("code %d, %+v, %q", code, web, errs)
	}
	if code, web, _ = brokerWithWebmailHost("", true); code != 0 || web == nil || web.WebmailHost != "" {
		t.Fatalf("off: code %d, %+v", code, web)
	}
}

func TestWebmailHostRefused(t *testing.T) {
	for _, value := range []string{"localhost", "Mail.example.org", "192.0.2.1", "mail.example.org,other.example.org", "mail.example.org{", "mail.example.org\nlistener x {", "*.example.org"} {
		if code, web, errs := brokerWithWebmailHost(value, true); code != 2 || web != nil || errs != "Invalid native broker configuration\n" {
			t.Errorf("%q: code %d, %+v, %q", value, code, web, errs)
		}
	}
	if code, _, _ := brokerWithWebmailHost("mail.example.org", false); code != 2 {
		t.Errorf("--webmail-host without --web-user: code %d", code)
	}
}
