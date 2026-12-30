package wizard

import (
	"slices"
	"strings"
	"testing"

	"sifruno/internal/hostaccounts"
)

// A CyberPanel backup's WordPress database takes a name of the account's:
// one taken here, or one under another account's prefix, stops the move
// before the account is made.
func TestRenamedDatabase(t *testing.T) {
	setup := func(database string) *migrationFixture {
		f := newMigrationFixture(t)
		f.broker.via, f.broker.pinned = hostaccounts.ViaArchive, false
		f.broker.plan.Databases[0].Name, f.broker.plan.Users[0].Grants[0].Database = database, database
		f.broker.archive = &hostaccounts.MigrationArchive{Panel: hostaccounts.PanelCyberPanel,
			WordPress: &hostaccounts.ArchiveWordPress{Source: "x7Kd92LmQpRt4a", Database: database, User: "shopone_wpu"}}
		return f
	}
	f := setup("shopone_wp")
	job := f.migrate(t)
	if job.State != StateSucceeded || job.Migration.SourceHost != "a CyberPanel backup file" {
		t.Fatalf("job: %+v %+v", job, job.Error)
	}
	if !slices.ContainsFunc(job.Steps, func(s Step) bool {
		return s.Name == StepDatabase && strings.Contains(s.Message, "x7Kd92LmQpRt4a is shopone_wp here")
	}) {
		t.Fatalf("steps: %+v", job.Steps)
	}
	for name, taken := range map[string]func(*migrationFixture){
		"on the server": func(f *migrationFixture) { f.dbs.server = map[string]bool{"database shopone_wp": true} },
		"user":          func(f *migrationFixture) { f.dbs.server = map[string]bool{"user shopone_wpu": true} },
	} {
		f := setup("shopone_wp")
		taken(f)
		job := f.migrate(t)
		if job.State != StateFailed || job.Error == nil || !strings.Contains(job.Error.Why, "on this server already") {
			t.Fatalf("%s: %+v %+v", name, job.State, job.Error)
		}
		if len(f.acc.accounts) != 0 {
			t.Errorf("%s: an account was made", name)
		}
	}
	// shopone's shopone_x_wp would lie inside the account shopone_x's names.
	f = setup("shopone_x_wp")
	f.acc.accounts = []hostaccounts.Account{{Username: "shopone_x", Domain: "x.example.test"}}
	job = f.migrate(t)
	if job.State != StateFailed || job.Error == nil || !strings.Contains(job.Error.Why, "under the account shopone_x") || len(f.acc.accounts) != 1 {
		t.Fatalf("%+v %+v", job.State, job.Error)
	}
}

// Only the user takes a new name, as a Plesk backup's may.
func TestRenamedDatabaseUser(t *testing.T) {
	for taken, want := range map[string]string{"": "", "user shopone_wpu": "The user of the database shopone_wp would be named shopone_wpu here", "database shopone_wp": "The database shopone_wp would keep its name here"} {
		f := newMigrationFixture(t)
		f.broker.via, f.broker.pinned = hostaccounts.ViaArchive, false
		f.broker.plan.Databases[0].Name, f.broker.plan.Users[0].Grants[0].Database = "shopone_wp", "shopone_wp"
		f.broker.archive = &hostaccounts.MigrationArchive{Panel: hostaccounts.PanelPlesk, WordPress: &hostaccounts.ArchiveWordPress{Source: "shopone_wp", Database: "shopone_wp", User: "shopone_wpu"}}
		if taken != "" {
			f.dbs.server = map[string]bool{taken: true}
		}
		job := f.migrate(t)
		if taken != "" {
			if job.State != StateFailed || job.Error == nil || !strings.Contains(job.Error.Why, want) || len(f.acc.accounts) != 0 {
				t.Errorf("%s: %+v %+v", taken, job.State, job.Error)
			}
			continue
		}
		if job.State != StateSucceeded || !slices.ContainsFunc(job.Steps, func(s Step) bool {
			return s.Name == StepDatabase && strings.Contains(s.Message, "shopone_wp keeps its name; its user is shopone_wpu here") && !strings.Contains(s.Message, "same passwords")
		}) {
			t.Errorf("job: %+v %+v", job, job.Error)
		}
	}
}

// A CyberPanel backup names the version as "PHP 8.1", which is not said twice.
func TestPHPOfMoveFromCyberPanel(t *testing.T) {
	for _, c := range []struct{ source, want, use, said string }{
		{"PHP 8.1", "8.1", "8.1", "PHP 8.1"},
		{"PHP 8.1", "8.1", "8.3", "PHP 8.1 on the old site and PHP 8.3 on the copy"},
		{"ea-php81", "8.1", "8.1", "PHP 8.1 (ea-php81)"},
	} {
		if got := phpOfMove(c.source, c.want, true, c.use); got != c.said {
			t.Errorf("%s on %s: %q, want %q", c.source, c.use, got, c.said)
		}
	}
}
