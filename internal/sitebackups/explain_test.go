package sitebackups

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"testing"

	"sifruno/internal/hostaccounts"
)

// jobErrors are the answers a backup or restore can end with: every step
// the broker names, with its own sentence for a person and with a
// program's output, the registry, the account service's errors, and an
// error the panel cannot place.
func jobErrors() []error {
	errs := []error{
		&registryError{errors.New("dial unix /run/mysqld/mysqld.sock: connect: no such file or directory")},
		hostaccounts.ErrConflict, hostaccounts.ErrInvalid, hostaccounts.ErrNotFound, hostaccounts.ErrRecovery, hostaccounts.ErrUnavailable,
		fmt.Errorf("broker call: %w", hostaccounts.ErrRecovery),
		errors.New("context deadline exceeded"),
	}
	for _, step := range []string{"target", "connect", "password", "repository", "space", "database", "dump", "state", "backup", "snapshot", "restore", "copy", "import", "objects", "config", "check", "prune"} {
		errs = append(errs,
			&hostaccounts.BackupError{Step: step, Detail: "restic: Fatal: unable to open repository at sftp:backup@backup.example.com:/srv/backups"},
			&hostaccounts.BackupError{Step: step, Detail: "The database alpha_wp has triggers, which run as a named MariaDB user. Free up disk space on the server, then try again, or ask whoever runs this server to check the broker."})
	}
	return errs
}

// What a person must not read first on a website's Backups page: the
// internal names, the admin's steps and the words the glossary retired.
var notForBoth = regexp.MustCompile(`(?i)account service|\bbroker\b|journalctl|\binstaller\b|\brestic\b|\bmariadb\b|\bregistry\b|under backups|set it up|free up disk space|check the storage server|whoever runs this server|\bsites?('s)?\b|\bsnapshots?\b|\brepositor(y|ies)\b|\bdrills?\b|\bexports?\b`)

// A failed backup or restore reads the same from its record as from the
// error itself, so the website's tab says what the job ended with.
func TestJobFailureReadsTheRecord(t *testing.T) {
	for _, kind := range []string{"backup", "restore"} {
		for _, err := range jobErrors() {
			_, step, detail := Explain(err, kind)
			reason, details := JobFailure(kind, step, detail)
			wantReason, wantDetails := jobFailure(err, kind)
			if reason != wantReason || details != wantDetails {
				t.Errorf("%s %v: from the record %q / %q, from the error %q / %q", kind, err, reason, details, wantReason, wantDetails)
			}
		}
	}
}

// The reason is plain words true for a website's customer as well as an
// admin; the admin's step, the internal names and the broker's own words
// are all under Technical details.
func TestJobFailureIsPlainForBothReaders(t *testing.T) {
	for _, kind := range []string{"backup", "restore"} {
		for _, err := range jobErrors() {
			message, step, detail := Explain(err, kind)
			reason, details := JobFailure(kind, step, detail)
			if reason == "" || !strings.HasSuffix(reason, ".") {
				t.Errorf("%s %v: reason %q", kind, err, reason)
			}
			if m := notForBoth.FindString(reason); m != "" {
				t.Errorf("%s %v: the reason says %q: %q", kind, err, m, reason)
			}
			if !strings.Contains(details, technical(detail)) {
				t.Errorf("%s %v: details %q lack the broker's words %q", kind, err, details, detail)
			}
			// Where Explain's message gave the admin a step, the details do;
			// a dump that grew too large says so itself (Explain names
			// MariaDB for every dump).
			for _, admin := range []string{"under Backups", "journalctl", "installer", "Free up disk space", "MariaDB is running"} {
				if step == "dump" && human(detail) && admin == "MariaDB is running" {
					continue
				}
				if strings.Contains(message, admin) && !strings.Contains(strings.ToLower(details), strings.ToLower(admin)) {
					t.Errorf("%s %v: Explain told the admin %q, the details do not: %q", kind, err, admin, details)
				}
			}
		}
	}
	for _, c := range []struct {
		kind, step, detail, reason string
		technical                  []string
	}{
		{"backup", "target", "no backup storage is set up", "Backup storage is not set up, so nothing was backed up.", []string{adminSetUpStorage, "no backup storage is set up"}},
		{"backup", "connect", "ssh: connect to host backup.example.com port 22: Connection refused", "The backup storage server could not be reached, so nothing was backed up.", []string{"host key under Backups", "Connection refused"}},
		{"restore", "space", "The backup needs up to 3.0 GiB of disk to restore. Free up disk space on the server, then try again.", "There is not enough free disk space on this server, so the website was not changed.", []string{adminFreeSpace, "3.0 GiB"}},
		{"backup", "database", "The database alpha_wp has an Oracle-mode package, \"pk\", which a backup cannot bring back.", "One of this website's databases could not be copied into the backup, so nothing was backed up.", []string{"alpha_wp has an Oracle-mode package"}},
		{"backup", "database", "ERROR 2002 (HY000): Can't connect", "The database server did not answer, so nothing was backed up.", []string{"MariaDB is running", "ERROR 2002"}},
		{"restore", "import", "ERROR 1064 (42000) at line 3", "The database could not be loaded from the backup, so it may be partly restored.", []string{"restore the database again", "ERROR 1064"}},
		{"restore", "objects", "The database alpha_wp has triggers or stored functions, and MariaDB on this server lets only an administrator make those, because it writes a binary log, so nothing was restored. Set log_bin_trust_function_creators=1.", "One of the backup's databases could not be restored into this website, so the website was not changed.", []string{"log_bin_trust_function_creators=1"}},
		{"restore", "objects", "The tables of the database alpha_wp were restored, but not all of its views, triggers, routines and events. view \"v\": ERROR 1064", "The database's tables were restored, but not all of its views, triggers, routines and events.", []string{"restore the database again", "ERROR 1064"}},
		{"restore", "copy", "The files were restored, but the web server's access to the website's folders could not be set again.", "The files were restored, but their access rights could not all be set as they should be.", []string{"access to the website's folders"}},
		{"backup", "", "account service: native account recovery required", "This website's hosting account has an unfinished change that must be checked first, so nothing was backed up.", []string{"account service: native account recovery required", "journalctl -u sifruno-broker"}},
		// The real reason first, for every sentence of the broker's about a
		// backup that lacks what was asked of it.
		{"restore", "snapshot", "That file or folder is not in this backup. Open the backup's files again and choose it from the list.", "That file or folder is not in this backup, so the website was not changed. Open the backup's files again and choose it from the list.", []string{"That file or folder is not in this backup."}},
		{"restore", "snapshot", "That backup is not one of this site's backups.", "That backup is not one of this website's backups, so the website was not changed.", []string{"this site's backups"}},
		{"restore", "snapshot", "That backup has no copy of the database alpha_wp.", "That backup has no copy of the database alpha_wp, so the website was not changed.", []string{"alpha_wp"}},
		{"restore", "copy", "cp: error writing '/home/alpha/public_html/a.jpg': No space left on device", "Copying the backup's files into this website stopped partway, so some files may already be restored. The website may be out of disk space.", []string{"No space left on device"}},
		{"backup", "", "account service: native account service unavailable", "The server's backup tools could not run, so nothing was backed up.", []string{"run the installer again"}},
		{"restore", "", "account service: native account not found", "This website's hosting account was not found, so the website was not changed. It may have been deleted.", []string{"native account not found"}},
		{"backup", "registry", "dial unix /run/mysqld/mysqld.sock: connect: no such file", "The panel could not read this website's list of databases, so nothing was backed up.", []string{"MariaDB is running", "database registry: dial unix"}},
		{"restore", "", "context deadline exceeded", "The server did not answer, so the panel cannot tell how the restore ended.", []string{"context deadline exceeded"}},
	} {
		reason, details := JobFailure(c.kind, c.step, c.detail)
		if reason != c.reason {
			t.Errorf("%s %s %q: reason %q", c.kind, c.step, c.detail, reason)
		}
		for _, want := range c.technical {
			if !strings.Contains(details, want) {
				t.Errorf("%s %s: details %q lack %q", c.kind, c.step, details, want)
			}
		}
	}
}

// The website's tab gets a copy: a failed backup or restore reworded, and
// everything else as the record has it.
func TestWebsiteResultLeavesTheRecord(t *testing.T) {
	if WebsiteResult(nil) != nil {
		t.Fatal("no result became one")
	}
	failed := &BackupResult{Kind: "backup", Status: "failed", Step: "target", Detail: "no backup storage is set up"}
	failed.Message, failed.Step, failed.Detail = Explain(&hostaccounts.BackupError{Step: "target", Detail: "no backup storage is set up"}, "backup")
	record := *failed
	got := WebsiteResult(failed)
	if *failed != record {
		t.Fatalf("the record changed: %+v", failed)
	}
	if got == failed || got.Message != "Backup storage is not set up, so nothing was backed up." || got.Step != "target" || !strings.Contains(got.Detail, adminSetUpStorage) || got.Kind != "backup" || got.Status != "failed" {
		t.Fatalf("website result %+v", got)
	}
	for _, r := range []*BackupResult{
		{Kind: "backup", Status: "succeeded", Message: "The site and its databases were backed up."},
		{Kind: "drill", Status: "failed", Message: "restic found a problem", Step: "check"},
		{Kind: "update", Status: "succeeded", Message: "WordPress was updated.", Snapshot: strings.Repeat("e", 64)},
		{Kind: "update", Status: "failed", Message: "The update stopped while updating the plugins.", Step: "plugins", Snapshot: strings.Repeat("e", 64)},
	} {
		if WebsiteResult(r) != r {
			t.Errorf("%+v was reworded", r)
		}
	}
}
