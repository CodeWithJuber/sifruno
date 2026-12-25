package sitebackups

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"sifruno/internal/hostaccounts"
)

func TestOpenTargetEndsTheWaitForStorage(t *testing.T) {
	b := &fakeBroker{accounts: []hostaccounts.Account{site("a", "alpha", true)}, openErr: &hostaccounts.BackupError{Step: "password"}}
	m, now := testManager(t, b)
	*now = now.Add(time.Hour)
	m.RunDue(context.Background(), *now)
	if m.st.NoStorageNight == "" {
		t.Fatal("the night without storage was not kept")
	}
	if _, err := m.OpenTarget(context.Background(), hostaccounts.BackupOpenInput{}, "admin"); err == nil || m.st.NoStorageNight == "" {
		t.Fatalf("a password that does not open it: %v", err)
	}
	b.openErr = nil
	if got, err := m.OpenTarget(context.Background(), hostaccounts.BackupOpenInput{}, "admin"); err != nil || !got.Configured || m.st.NoStorageNight != "" {
		t.Fatalf("opened: %+v %v", got, err)
	}
}

// The saved password opens every backup in the storage. It goes to the
// account service and stays out of the panel's own file and results.
func TestOpenTargetKeepsNoPassword(t *testing.T) {
	ctx := context.Background()
	secret := strings.Repeat("Q", 43)
	b := &fakeBroker{accounts: []hostaccounts.Account{site("a", "alpha", true)}}
	m, _ := testManager(t, b)
	for _, refusal := range []error{&hostaccounts.BackupError{Step: "password", Detail: "The password does not open the backup repository in that storage folder."}, nil} {
		b.openErr = refusal
		status, err := m.OpenTarget(ctx, hostaccounts.BackupOpenInput{Host: "one.example.test", Port: 22, User: "backup", Path: "/srv/backups", Password: secret, Replace: true}, "admin")
		if (err != nil) != (refusal != nil) || b.openIn.Password != secret {
			t.Fatalf("the account service did not get the password, or its answer was lost: %v", err)
		}
		file, readErr := os.ReadFile(m.path)
		if readErr != nil && !(refusal != nil && errors.Is(readErr, os.ErrNotExist)) {
			t.Fatal(readErr)
		}
		if shown := fmt.Sprintf("%+v %v %+v %+v %s", status, err, m.Server(), m.st, file); strings.Contains(shown, secret) {
			t.Fatal("the panel kept or answered the saved password")
		}
	}
}

func oldBackupOf(user string, dbs ...string) (hostaccounts.OldWebsite, hostaccounts.Snapshot) {
	snap := hostaccounts.Snapshot{ID: strings.Repeat("d", 64), Databases: dbs}
	return hostaccounts.OldWebsite{AccountID: strings.Repeat("9", 32), Username: user, Domain: "old.example", Snapshots: []hostaccounts.Snapshot{snap}}, snap
}

func TestRestoreOldPairsTheDatabases(t *testing.T) {
	ctx := context.Background()
	for name, c := range map[string]struct {
		user    string
		dbs     []string
		into    hostaccounts.Account
		pairs   []hostaccounts.OldDatabase
		missing []string
		what    string
	}{
		"the same names":        {"beta", []string{"beta_shop", "beta_wp"}, site("b", "beta", true), []hostaccounts.OldDatabase{{From: "beta_shop", To: "beta_shop"}, {From: "beta_wp", To: "beta_wp"}}, nil, "both"},
		"another user name":     {"old", []string{"old_shop"}, site("b", "beta", true), []hostaccounts.OldDatabase{{From: "old_shop", To: "beta_shop"}}, nil, "both"},
		"one of each":           {"old", []string{"old_blog"}, site("a", "alpha", true), []hostaccounts.OldDatabase{{From: "old_blog", To: "alpha_wp"}}, nil, "both"},
		"one is not here":       {"old", []string{"old_wp", "old_crm", "old_abc"}, site("b", "beta", true), nil, []string{"beta_abc", "beta_crm"}, ""},
		"a backup without any":  {"old", nil, site("b", "beta", true), []hostaccounts.OldDatabase{}, nil, "files"},
		"a website without any": {"old", []string{"old_wp"}, site("c", "gamma", true), nil, []string{"gamma_wp"}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			b := &fakeBroker{configured: true, config: hostaccounts.ConfigWordPress}
			m, _ := testManager(t, b)
			from, snap := oldBackupOf(c.user, c.dbs...)
			started, err := m.RestoreOld(ctx, c.into, from, snap, "admin")
			m.Wait()
			if c.missing != nil {
				var missing *MissingDatabasesError
				if !errors.As(err, &missing) || !slices.Equal(missing.Names, c.missing) || len(b.oldIn) != 0 || m.Site(c.into.ID).Running != nil {
					t.Fatalf("%v, %+v", err, b.oldIn)
				}
				return
			}
			if err != nil || started.Kind != "restore" || len(b.oldIn) != 1 {
				t.Fatalf("%+v %v %+v", started, err, b.oldIn)
			}
			if in := b.oldIn[0]; !slices.Equal(in.Databases, c.pairs) || in.AccountID != from.AccountID || in.Snapshot != snap.ID || in.ExpectedRevision != c.into.Revision || in.Reason == "" {
				t.Fatalf("the broker got %+v", in)
			}
			last := m.Site(c.into.ID).LastRestore
			if last == nil || last.Status != "succeeded" || last.What != c.what {
				t.Fatalf("recorded %+v", last)
			}
		})
	}
}

// The website's own customer reads the result as well: it says what is left
// to do and does not name the server's insides.
func TestRestoreOldSaysWhatIsLeft(t *testing.T) {
	for config, want := range map[string]string{
		hostaccounts.ConfigWordPress: "WordPress was connected to the database here.",
		hostaccounts.ConfigUnread:    "into wp-config.php.",
		hostaccounts.ConfigNone:      "into the website's own settings.",
	} {
		b := &fakeBroker{configured: true, config: config}
		m, _ := testManager(t, b)
		from, snap := oldBackupOf("old", "old_wp")
		if _, err := m.RestoreOld(context.Background(), site("a", "alpha", true), from, snap, "admin"); err != nil {
			t.Fatal(err)
		}
		m.Wait()
		got := m.Site(strings.Repeat("a", 32)).LastRestore.Message
		if !strings.Contains(got, want) || notForBoth.MatchString(got) || strings.Contains(got, "old.example") {
			t.Errorf("%s: %q", config, got)
		}
	}
	b := &fakeBroker{configured: true, oldErr: &hostaccounts.BackupError{Step: "config", Detail: "The files and databases were restored, but the database user alpha_wp could not be given the password."}}
	m, _ := testManager(t, b)
	from, snap := oldBackupOf("old", "old_wp")
	if _, err := m.RestoreOld(context.Background(), site("a", "alpha", true), from, snap, "admin"); err != nil {
		t.Fatal(err)
	}
	m.Wait()
	last := m.Site(strings.Repeat("a", 32)).LastRestore
	if last.Status != "failed" || !last.Old || !WebsiteResult(last).Old || !strings.Contains(last.Message, "alpha_wp") || !strings.Contains(WebsiteResult(last).Message, "cannot sign in to its database yet") {
		t.Fatalf("%+v", last)
	}
}

// Neither opening old backups nor listing old websites is about one website
// here, so no way either can fail speaks of one, least of all a deleted one.
func TestExplainOldBackups(t *testing.T) {
	errs := []error{hostaccounts.ErrInvalid, hostaccounts.ErrNotFound, hostaccounts.ErrRecovery, hostaccounts.ErrUnavailable, errors.New("context deadline exceeded")}
	for _, step := range []string{"target", "connect", "password", "repository", "snapshot", "in_use"} {
		errs = append(errs, &hostaccounts.BackupError{Step: step, Detail: "Fatal: unable to open repository"})
	}
	for _, kind := range []string{"open", "old"} {
		for _, err := range errs {
			message, _, _ := Explain(err, kind)
			if !strings.HasSuffix(message, ".") || strings.Contains(message, "site's") || strings.Contains(message, "The site") || strings.Contains(message, "deleted") {
				t.Errorf("%s %v: %q", kind, err, message)
			}
		}
		if message, _, detail := Explain(hostaccounts.ErrNotFound, kind); !strings.Contains(message, "It may be older than the panel: run the installer again, then try again.") || !strings.Contains(detail, hostaccounts.ErrNotFound.Error()) {
			t.Errorf("%s from an older account service: %q %q", kind, message, detail)
		}
	}
	if message, _, _ := Explain(&hostaccounts.BackupError{Step: "connect"}, "old"); !strings.Contains(message, "so the old websites cannot be listed. Check its address") {
		t.Errorf("a list that failed: %q", message)
	}
}

// Opening backups with a saved password explains itself in its own words:
// the same step means something else when storage is set up anew.
func TestExplainOpening(t *testing.T) {
	for step, want := range map[string]string{
		"password":   "Check that you copied all of it",
		"repository": "the one the old server kept its backups in",
		"connect":    "this server's backup key, not the old server's",
		"in_use":     "Backup storage is already set up here. Nothing changed.",
	} {
		got, gotStep, _ := Explain(&hostaccounts.BackupError{Step: step, Detail: "Backup storage is already set up here."}, "open")
		if !strings.Contains(got, want) || gotStep != step {
			t.Errorf("%s: %q", step, got)
		}
	}
}
