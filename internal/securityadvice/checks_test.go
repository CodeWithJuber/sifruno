package securityadvice

import (
	"fmt"
	"maps"
	"os"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"sifruno/internal/olsweb"
)

var now = time.Date(2027, 1, 1, 10, 0, 0, 0, time.UTC)

func site(n int) Website {
	return Website{AccountID: fmt.Sprintf("id%d", n), Domain: fmt.Sprintf("site%d.example", n)}
}

// Each check in its good, bad and unknown states. An unknown state that
// comes only from a source that failed is CouldNotRead, which
// internal/api/security_advice_test.go covers for every check.
func TestChecks(t *testing.T) {
	day := 24 * time.Hour
	type want struct {
		state        State
		code         string
		count, total int
	}
	for _, c := range []struct {
		name string
		got  Check
		id   string
		want want
	}{
		{"every admin has a second step", CheckAdmins(SignIns{Admins: 2, SecondStep: 2}), Admins, want{Good, "second_step", 2, 2}},
		{"an admin without one", CheckAdmins(SignIns{Admins: 3, SecondStep: 2, LinksOpen: 1}), Admins, want{Bad, "no_second_step", 1, 3}},
		{"a setup link waits", CheckAdmins(SignIns{Admins: 1, SecondStep: 1, LinksOpen: 2}), Admins, want{Bad, "link_open", 2, 3}},
		{"only the access key", CheckAdmins(SignIns{}), Admins, want{Bad, "no_admin", 0, 0}},

		{"no token", CheckAPITokens(SignIns{}), APITokens, want{Good, "none", 0, 0}},
		{"tokens in use", CheckAPITokens(SignIns{Tokens: 2}), APITokens, want{Good, "in_use", 2, 2}},
		{"a token nobody uses", CheckAPITokens(SignIns{Tokens: 3, TokensIdle: 1}), APITokens, want{Bad, "idle", 1, 3}},

		{"firewall on", CheckFirewall(true, true), Firewall, want{Good, "on", 0, 0}},
		{"firewall off", CheckFirewall(true, false), Firewall, want{Bad, "off", 0, 0}},
		{"no firewall", CheckFirewall(false, false), Firewall, want{Bad, "not_installed", 0, 0}},

		{"blocking on", CheckSignInBlocking(true, true, true, 2), SignInBlocking, want{Good, "on", 0, 0}},
		{"blocking off", CheckSignInBlocking(true, false, true, 0), SignInBlocking, want{Bad, "off", 0, 0}},
		{"blocking on, fail2ban stopped", CheckSignInBlocking(true, true, false, 0), SignInBlocking, want{Bad, "stopped", 0, 0}},
		{"blocking on, no jail", CheckSignInBlocking(true, true, true, 0), SignInBlocking, want{Bad, "stopped", 0, 0}},
		{"no fail2ban", CheckSignInBlocking(false, false, false, 0), SignInBlocking, want{Bad, "not_installed", 0, 0}},

		{"web firewall blocks", CheckWebFirewall(true, true, true, true), WebFirewall, want{Good, "blocks", 0, 0}},
		{"web firewall only detects", CheckWebFirewall(true, true, true, false), WebFirewall, want{Bad, "detects_only", 0, 0}},
		{"web firewall off", CheckWebFirewall(true, true, false, true), WebFirewall, want{Bad, "off", 0, 0}},
		{"web firewall on without its files", CheckWebFirewall(true, false, true, true), WebFirewall, want{Bad, "files_missing", 0, 0}},
		{"no web firewall", CheckWebFirewall(false, false, false, false), WebFirewall, want{Bad, "not_set_up", 0, 0}},

		{"a web server with the fixes", CheckWebServer("1.9.5"), WebServer, want{Good, "fixed", 0, 0}},
		{"a later web server", CheckWebServer("1.10.0"), WebServer, want{Good, "fixed", 0, 0}},
		{"a web server before the fixes", CheckWebServer("1.9.4"), WebServer, want{Bad, "old", 0, 0}},
		{"a web server of an older line", CheckWebServer("1.8.20"), WebServer, want{Bad, "old", 0, 0}},
		{"a web server's version nobody can read", CheckWebServer("1.9"), WebServer, want{Unknown, Unread, 0, 0}},
		{"no web server version", CheckWebServer(""), WebServer, want{Unknown, Unread, 0, 0}},

		{"newest release", CheckUpdates(true, true, false, "v1.4.0", now.Add(-time.Hour), now), Updates, want{Good, "newest", 0, 0}},
		{"newer release", CheckUpdates(true, true, true, "v1.5.0", now.Add(-30*day), now), Updates, want{Bad, "newer", 0, 0}},
		{"never asked", CheckUpdates(true, false, false, "", time.Time{}, now), Updates, want{Unknown, "not_asked", 0, 0}},
		{"asked long ago", CheckUpdates(true, true, false, "v1.4.0", now.Add(-8*day), now), Updates, want{Unknown, "asked_long_ago", 0, 0}},
		{"no release", CheckUpdates(false, true, false, "v1.4.0", now, now), Updates, want{Unknown, "not_a_release", 0, 0}},

		{"Let's Encrypt", CheckPanelCertificate("lets_encrypt", now.Add(day), now), PanelCertificate, want{Good, "trusted", 0, 0}},
		{"own file", CheckPanelCertificate("operator", now.Add(day), now), PanelCertificate, want{Good, "own", 0, 0}},
		{"own file ended", CheckPanelCertificate("operator", now, now), PanelCertificate, want{Bad, "ended", 0, 0}},
		{"self-signed", CheckPanelCertificate("self_signed", now.Add(day), now), PanelCertificate, want{Bad, "self_signed", 0, 0}},
		{"this server only", CheckPanelCertificate("", time.Time{}, now), PanelCertificate, want{Good, "this_server_only", 0, 0}},
		{"a kind of later", CheckPanelCertificate("other", now.Add(day), now), PanelCertificate, want{Unknown, Unread, 0, 0}},

		{"alerts by email", CheckAlerts(AlertWay{On: true}, AlertWay{Unread: true}), Alerts, want{Good, "email", 0, 0}},
		{"alerts by webhook", CheckAlerts(AlertWay{On: true, Failed: true}, AlertWay{On: true}), Alerts, want{Good, "webhook", 0, 0}},
		{"alerts that do not arrive", CheckAlerts(AlertWay{On: true, Failed: true}, AlertWay{}), Alerts, want{Bad, "not_delivered", 0, 0}},
		{"an alert nobody confirmed", CheckAlerts(AlertWay{On: true, Unsure: true}, AlertWay{On: true, Failed: true}), Alerts, want{Unknown, "not_confirmed", 0, 0}},
		{"no account to send the next from", CheckAlerts(AlertWay{Unsure: true}, AlertWay{}), Alerts, want{Bad, "off", 0, 0}},
		{"no alerts", CheckAlerts(AlertWay{}, AlertWay{}), Alerts, want{Bad, "off", 0, 0}},
		{"the email setting unread", CheckAlerts(AlertWay{Unread: true}, AlertWay{}), Alerts, want{Unknown, Unread, 0, 0}},
		{"the webhook setting unread", CheckAlerts(AlertWay{On: true, Failed: true}, AlertWay{Unread: true}), Alerts, want{Unknown, Unread, 0, 0}},

		{"weekly scan", CheckScanner(true, true, true, now.Add(-7*day), now), MalwareScanner, want{Good, "weekly", 0, 0}},
		{"no weekly scan", CheckScanner(true, true, false, now, now), MalwareScanner, want{Bad, "not_weekly", 0, 0}},
		{"signatures of last week", CheckScanner(true, true, false, now.Add(-7*day-time.Hour), now), MalwareScanner, want{Bad, "old_signatures", 0, 0}},
		{"no signatures", CheckScanner(true, false, true, time.Time{}, now), MalwareScanner, want{Bad, "no_signatures", 0, 0}},
		{"no scanner", CheckScanner(false, false, true, time.Time{}, now), MalwareScanner, want{Bad, "not_installed", 0, 0}},

		{"nothing found", CheckMalwareFound([]ScannedWebsite{{Website: site(1), Scanned: true, At: now.Add(-14 * day)}}, now), MalwareFound, want{Good, "nothing_found", 1, 1}},
		{"no website to scan", CheckMalwareFound(nil, now), MalwareFound, want{Good, "no_websites", 0, 0}},
		{"found, others unread", CheckMalwareFound([]ScannedWebsite{{Website: site(1), Unread: true}, {Website: site(2), Scanned: true, At: now.Add(-14 * day), Open: 3}, {Website: site(3)}}, now), MalwareFound, want{Bad, "found", 1, 3}},
		{"one unread", CheckMalwareFound([]ScannedWebsite{{Website: site(1), Unread: true}, {Website: site(2), Scanned: true, At: now.Add(-14 * day)}, {Website: site(3)}}, now), MalwareFound, want{Unknown, "some_unread", 1, 3}},
		{"scanned long ago", CheckMalwareFound([]ScannedWebsite{{Website: site(1), Scanned: true, At: now.Add(-15 * day)}, {Website: site(2), Scanned: true, At: now}}, now), MalwareFound, want{Unknown, "not_scanned", 1, 2}},
		{"found long ago", CheckMalwareFound([]ScannedWebsite{{Website: site(1), Scanned: true, At: now.Add(-90 * day), Open: 1}}, now), MalwareFound, want{Bad, "found", 1, 1}},
		{"one not scanned", CheckMalwareFound([]ScannedWebsite{{Website: site(1)}, {Website: site(2), Scanned: true, At: now.Add(-14 * day)}}, now), MalwareFound, want{Unknown, "not_scanned", 1, 2}},

		{"certificates in place", CheckWebsiteCertificates([]CertifiedWebsite{{site(1), now.Add(day)}}, now), WebsiteCertificates, want{Good, "in_place", 1, 1}},
		{"no website to certify", CheckWebsiteCertificates(nil, now), WebsiteCertificates, want{Good, "no_websites", 0, 0}},
		{"one ended", CheckWebsiteCertificates([]CertifiedWebsite{{site(1), now.Add(day)}, {site(2), now}}, now), WebsiteCertificates, want{Bad, "ended", 1, 2}},
		{"one missing", CheckWebsiteCertificates([]CertifiedWebsite{{site(1), time.Time{}}, {site(2), now.Add(day)}}, now), WebsiteCertificates, want{Bad, "missing", 1, 2}},
		{"ended and missing", CheckWebsiteCertificates([]CertifiedWebsite{{site(1), time.Time{}}, {site(2), now}}, now), WebsiteCertificates, want{Bad, "ended_or_missing", 2, 2}},

		{"only a website that waits", CheckWebsiteCertificates(nil, now, site(1)), WebsiteCertificates, want{Unknown, "needs_check", 1, 1}},
		{"one ended, one waits", CheckWebsiteCertificates([]CertifiedWebsite{{site(1), now}}, now, site(2)), WebsiteCertificates, want{Bad, "ended", 1, 2}},

		{"PHP with fixes", CheckPHPVersions([]PHPWebsite{{site(1), "8.3"}, {site(2), "8.4"}}, now), PHPVersions, want{Good, "supported", 2, 2}},
		{"no website with PHP", CheckPHPVersions(nil, now), PHPVersions, want{Good, "no_websites", 0, 0}},
		{"PHP past its end", CheckPHPVersions([]PHPWebsite{{site(1), "8.3"}, {site(2), "8.1"}, {site(3), "9.9"}}, now), PHPVersions, want{Bad, "ended", 1, 3}},
		{"a PHP version not listed", CheckPHPVersions([]PHPWebsite{{site(1), "8.3"}, {site(2), "9.9"}}, now), PHPVersions, want{Unknown, "not_known", 1, 2}},
		{"no PHP version", CheckPHPVersions([]PHPWebsite{{site(1), ""}}, now), PHPVersions, want{Unknown, "not_known", 1, 1}},

		{"PHP with fixes, one waits", CheckPHPVersions([]PHPWebsite{{site(1), "8.3"}}, now, site(2)), PHPVersions, want{Unknown, "needs_check", 1, 2}},

		{"recent, one waits for a check", CheckBackups(true, false, []BackedUpWebsite{{Website: site(1), At: now}}, now, site(2)), Backups, want{Unknown, "needs_check", 1, 2}},
		{"recent backups", CheckBackups(true, false, []BackedUpWebsite{{Website: site(1), At: now.Add(-8 * time.Hour)}}, now), Backups, want{Good, "recent", 1, 1}},
		{"recent, one is new", CheckBackups(true, false, []BackedUpWebsite{{Website: site(1), At: now.Add(-8 * time.Hour)}, {Website: site(2), Waits: true}}, now), Backups, want{Good, "recent_some_new", 1, 2}},
		{"nothing to back up", CheckBackups(true, false, nil, now), Backups, want{Good, "no_websites", 0, 0}},
		{"no storage", CheckBackups(false, false, nil, now), Backups, want{Bad, "no_storage", 0, 0}},
		{"a failed backup", CheckBackups(true, false, []BackedUpWebsite{{Website: site(1), Failed: true, At: now}, {Website: site(2), At: now.Add(-9 * day)}}, now), Backups, want{Bad, "failed", 1, 2}},
		{"an old backup", CheckBackups(true, false, []BackedUpWebsite{{Website: site(1), At: now.Add(-49 * time.Hour)}}, now), Backups, want{Bad, "old", 1, 1}},
		{"never backed up, and not new", CheckBackups(true, false, []BackedUpWebsite{{Website: site(1)}}, now), Backups, want{Bad, "old", 1, 1}},
		{"storage that is not locked", CheckBackups(true, true, []BackedUpWebsite{{Website: site(1), At: now.Add(-8 * time.Hour)}}, now), Backups, want{Bad, "not_locked", 0, 0}},
		{"not locked, and no website yet", CheckBackups(true, true, nil, now), Backups, want{Bad, "not_locked", 0, 0}},
		{"not locked and failed", CheckBackups(true, true, []BackedUpWebsite{{Website: site(1), Failed: true, At: now}}, now), Backups, want{Bad, "failed", 1, 1}},
		{"not locked, and one waits for a check", CheckBackups(true, true, []BackedUpWebsite{{Website: site(1), At: now}}, now, site(2)), Backups, want{Bad, "not_locked", 0, 0}},
		{"the first night is to come", CheckBackups(true, false, []BackedUpWebsite{{Website: site(1), Waits: true}}, now), Backups, want{Unknown, "first_night_to_come", 0, 0}},
	} {
		if got := (want{c.got.State, c.got.Code, c.got.Count, c.got.Total}); c.got.ID != c.id || got != c.want {
			t.Errorf("%s: %s %+v, want %s %+v", c.name, c.got.ID, got, c.id, c.want)
		}
		if c.got.State == Unknown && c.got.Code == Unread && c.got.Technical == "" {
			t.Errorf("%s: no word on why", c.name)
		}
	}
}

func TestAWebsiteCheckNamesTheFirstFew(t *testing.T) {
	var sites []CertifiedWebsite
	for n := range 9 {
		sites = append(sites, CertifiedWebsite{Website: site(n)})
	}
	got := CheckWebsiteCertificates(sites, now)
	if got.Count != 9 || len(got.Websites) != maxWebsites || got.Websites[0] != site(0) {
		t.Fatalf("%+v", got)
	}
	c := CheckPHPVersions([]PHPWebsite{{site(1), "8.2"}, {site(2), "7.4"}, {site(3), "8.2"}}, now)
	if c.Version != "7.4, 8.2" {
		t.Fatalf("versions %q", c.Version)
	}
	if got := CheckUpdates(true, true, true, "v1.5.0", now, now); got.Version != "v1.5.0" {
		t.Fatalf("release %q", got.Version)
	}
}

// Every PHP version the panel offers has its line in the table, so a new one
// is not forgotten; a version's last day still counts as supported.
func TestPHPEnds(t *testing.T) {
	for _, v := range olsweb.PHPVersions {
		if !PHPListed(v) {
			t.Errorf("PHP %s is not in phpEnds", v)
		}
	}
	for v, day := range phpEnds {
		if _, err := time.Parse(time.DateOnly, day); err != nil {
			t.Errorf("%s: %v", v, err)
		}
	}
	// The panel's pages mark the same versions.
	source, err := os.ReadFile("../../web/src/lib/websites-api.ts")
	if err != nil {
		t.Fatal(err)
	}
	_, table, _ := strings.Cut(string(source), "const phpEnds: Record<string, string> = {")
	table, _, _ = strings.Cut(table, "}")
	web := map[string]string{}
	for _, m := range regexp.MustCompile(`"([0-9.]+)": "([0-9-]+)"`).FindAllStringSubmatch(table, -1) {
		web[m[1]] = m[2]
	}
	if !maps.Equal(web, phpEnds) {
		t.Errorf("web/src/lib/websites-api.ts has other dates: %v", web)
	}
	last := time.Date(2026, 12, 31, 23, 59, 0, 0, time.UTC)
	if PHPEnded("8.2", last) || !PHPEnded("8.2", last.Add(time.Minute)) || PHPEnded("9.9", now) {
		t.Error("8.2 ends after 31 December 2026, and a version not listed is not known to have ended")
	}
	versions := []string{"8.10", "7.4", "8.3"}
	slices.SortFunc(versions, comparePHP)
	if !slices.Equal(versions, []string{"7.4", "8.3", "8.10"}) {
		t.Errorf("order %v", versions)
	}
}

func TestCount(t *testing.T) {
	checks := []Check{good(Firewall, "on"), good(Admins, "second_step"), bad(Backups, "no_storage"), bad(Alerts, "off"), CouldNotRead(Updates, "x"), unknown(MalwareFound, "not_scanned")}
	if got := Count(checks, nil); got != (Score{Good: 2, Counted: 4, Unknown: 2}) {
		t.Errorf("%+v", got)
	}
	aside := map[string]Aside{Backups: {}, Firewall: {}, Updates: {}, "a_later_one": {}}
	if got := Count(checks, aside); got != (Score{Good: 1, Counted: 2, Unknown: 1}) {
		t.Errorf("with some aside: %+v", got)
	}
	if got := Count(nil, nil); !reflect.DeepEqual(got, Score{}) {
		t.Errorf("none: %+v", got)
	}
}
