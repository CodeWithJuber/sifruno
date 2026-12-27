package olsweb

import (
	"errors"
	"strings"
	"testing"
)

const webmailMap = "  map                     sifruno_webmail mail.example.org\n"

// The mail server's own name is mapped to the installer's webmail vhost on
// both ports, and the panel's other names keep the challenge-only one.
func TestWebmailHostIsMappedOnEveryListener(t *testing.T) {
	s := baseServer()
	s.ChallengeHosts = []string{"panel.example.org", "mail.example.org"}
	s.ChallengeUser, s.ChallengeGroup = "nobody", "nobody"
	s.WebmailHost = "mail.example.org"
	files, err := Render(s)
	if err != nil {
		t.Fatal(err)
	}
	server := string(files[ServerConfigPath])
	plain, secure := listenerBlock(t, server, "sifruno-http"), listenerBlock(t, server, "sifruno-https")
	if strings.Count(plain, webmailMap) != 1 || strings.Count(secure, webmailMap) != 1 {
		t.Errorf("webmail is not mapped once per listener:\n%s\n%s", plain, secure)
	}
	if !strings.Contains(plain, "sifruno-panel panel.example.org\n") || strings.Count(server, "mail.example.org") != 2 {
		t.Errorf("the panel's names:\n%s", plain)
	}
	// The vhost itself is the installer's.
	if strings.Contains(server, "virtualhost "+WebmailVhost) || strings.HasPrefix(WebmailVhost, NamePrefix) {
		t.Error("the render has webmail's vhost, or would take it for a site's")
	}
	for path := range files {
		if strings.Contains(path, "webmail") {
			t.Errorf("rendered %s", path)
		}
	}
}

// Webmail needs port 443 with no website at all, and with it alone there is
// no challenge vhost.
func TestWebmailHostAloneRendersTheSecureListener(t *testing.T) {
	files, err := Render(Server{Listeners: baseServer().Listeners, ChallengeHosts: []string{"mail.example.org"}, ChallengeUser: "nobody", ChallengeGroup: "nobody", WebmailHost: "mail.example.org"})
	if err != nil {
		t.Fatal(err)
	}
	server := string(files[ServerConfigPath])
	if !strings.Contains(listenerBlock(t, server, "sifruno-http"), webmailMap) || !strings.Contains(listenerBlock(t, server, "sifruno-https"), webmailMap) || strings.Contains(server, "sifruno-panel") || len(files) != 1 {
		t.Fatalf("%d files:\n%s", len(files), server)
	}
}

// A website that already has the name, or its www. form, keeps it.
func TestWebmailHostLeavesAWebsiteItsName(t *testing.T) {
	for _, host := range []string{"shop.example.com", "www.shop.example.com"} {
		s := baseServer()
		before, err := Render(s)
		if err != nil {
			t.Fatal(err)
		}
		s.WebmailHost = host
		after, err := Render(s)
		if err != nil {
			t.Fatal(err)
		}
		if string(before[ServerConfigPath]) != string(after[ServerConfigPath]) {
			t.Errorf("%s changed the render", host)
		}
	}
}

func TestWebmailHostHostile(t *testing.T) {
	for _, host := range []string{"192.0.2.1", "Mail.example.org", "localhost", "*.example.org", "mail.example.org other", "mail.example.org\nlistener x {", "mail.example.org, *"} {
		s := baseServer()
		s.WebmailHost = host
		var field *FieldError
		if files, err := Render(s); files != nil || !errors.As(err, &field) || field.Field != "webmail_host" {
			t.Errorf("%q: %v", host, err)
		}
	}
}
