// Package alerts tells the admin when the server needs attention. The panel
// runs a fixed list of checks every few minutes (a stopped hosting
// service, a volume nearly full, a
// website near or at its own disk limit, a website's certificate about to
// end, a website's last backup failed, a hosting account that needs a
// check, the last restore test failed, a PHP limit AI help raised by
// itself), keeps what it found for Settings,
// and sends one message to one webhook address, by email (email.go) or
// both when something starts or stops needing attention.
//
// Every check reads what the panel already knows: the server monitor
// (internal/serverinfo), the account list and the disk use the Websites
// page reads, and the backup and restore test results internal/sitebackups
// keeps. Nothing here asks the root broker for anything new: each read is
// one the panel already makes. The settings, the findings and the last
// delivery are kept in one private file (store.go); the webhook address in
// it is a secret, because chat webhooks carry their token in the address.
package alerts

import (
	"fmt"
	"strings"
	"time"
)

// The kinds of check, which are also the first part of a finding's key.
const (
	KindDisk            = "disk"
	KindCertificate     = "certificate"
	KindBackup          = "backup"
	KindWebsiteDisk     = "website-disk"
	KindWebsiteTraffic  = "website-traffic"
	KindRecovery        = "recovery"
	KindRestoreTest     = "restore-test"
	KindWebService      = "web-service"
	KindDatabaseService = "database-service"
	KindBrokerService   = "broker-service"
	KindDNSService      = "dns-service"
	KindMailService     = "mail-service"
	// The second name server (second.go).
	KindSecondNameServer = "second-name-server"
	// AI help that raises PHP limits by itself (internal/api/ai_help_auto.go):
	// what it did, and where it gave up.
	KindAIHelp = "ai-help"
)

// The thresholds, as the Settings page states them. The three percents are
// where an alert starts until an admin sets others (limits.go).
// WebsiteDiskNearPercent
// is the panel's own line for a website's disk: usageWarningPercent in
// web/src/lib/site-tools-api.ts, where the website's disk gauge turns and
// its Overview says it is getting full. WebsiteTrafficNearPercent is
// trafficNearPercent in web/src/lib/plan-counts.ts. Keep each two equal.
const (
	DiskFullPercent           = 85
	CertificateDays           = 14
	WebsiteDiskNearPercent    = 80
	WebsiteTrafficNearPercent = 80
)

// Interval is how often the checks run; FirstRun is how long after the
// panel starts they run the first time, so the server monitor has a sample.
const (
	Interval = 5 * time.Minute
	FirstRun = 30 * time.Second
)

// Finding is one thing that needs attention. Key is stable while the same
// thing needs attention ("disk:disk-1", "certificate:<website id>",
// "website-disk:<website id>:near", "website-traffic:<website id>:over",
// "recovery:<account id>",
// "restore-test:<website id>"), so the same problem is reported once.
// Title and Detail are plain words a person reads. Since is when the panel
// first saw it. Website is the website's id for a website's finding, so
// the panel can link to the tab that fixes it.
type Finding struct {
	Key     string    `json:"key"`
	Kind    string    `json:"kind"`
	Title   string    `json:"title"`
	Detail  string    `json:"detail"`
	Since   time.Time `json:"since"`
	Website string    `json:"website,omitempty"`
}

// Message is the JSON a delivery posts. Text alone reads well, because
// chat tools (Slack-compatible incoming webhooks) show only text.
type Message struct {
	Text     string    `json:"text"`
	Server   string    `json:"server"`
	New      []Finding `json:"new"`
	Resolved []Finding `json:"resolved"`
}

// maxListed bounds how many findings the text names; the arrays hold all.
const maxListed = 20

// newMessage words what changed. server is the host name the panel runs on.
func newMessage(server string, added, resolved []Finding) Message {
	var b strings.Builder
	fmt.Fprintf(&b, "Sifruno on %s: ", server)
	switch {
	case len(added) > 0 && len(resolved) > 0:
		fmt.Fprintf(&b, "%s now %s attention, and %s no longer %s.", things(len(added)), needs(len(added)), things(len(resolved)), does(len(resolved)))
	case len(added) > 0:
		fmt.Fprintf(&b, "%s %s attention.", things(len(added)), needs(len(added)))
	default:
		fmt.Fprintf(&b, "%s no longer %s attention.", things(len(resolved)), needs(len(resolved)))
	}
	list(&b, "Needs attention: ", added)
	list(&b, "Resolved: ", resolved)
	b.WriteString("\nSee them in the panel under Settings, Alerts.")
	if added == nil {
		added = []Finding{}
	}
	if resolved == nil {
		resolved = []Finding{}
	}
	return Message{Text: b.String(), Server: server, New: added, Resolved: resolved}
}

// testMessage is the message "Send a test alert" sends: marked as a test
// in its first words, with nothing in the arrays.
func testMessage(server string) Message {
	return Message{
		Text:   fmt.Sprintf("Test alert from Sifruno on %s. Nothing needs attention because of this message: it shows that alerts reach this place. Real alerts say what needs attention, and again when it is resolved.", server),
		Server: server, New: []Finding{}, Resolved: []Finding{},
	}
}

func list(b *strings.Builder, label string, fs []Finding) {
	for i, f := range fs {
		if i == maxListed {
			fmt.Fprintf(b, "\n- and %d more", len(fs)-maxListed)
			return
		}
		b.WriteString("\n- " + label + f.Title)
	}
}

func things(n int) string {
	if n == 1 {
		return "1 thing"
	}
	return fmt.Sprintf("%d things", n)
}

func needs(n int) string {
	if n == 1 {
		return "needs"
	}
	return "need"
}

func does(n int) string {
	if n == 1 {
		return "does"
	}
	return "do"
}
