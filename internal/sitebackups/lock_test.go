package sitebackups

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"sifruno/internal/hostaccounts"
)

func addOnlyBroker(lock hostaccounts.BackupLock) *fakeBroker {
	return &fakeBroker{configured: true, lock: &lock, target: &hostaccounts.BackupTarget{Host: "backup.example.com", Port: 22, User: "sifruno", Path: "/srv/backups/web1", AppendOnly: true},
		accounts: []hostaccounts.Account{site("a", "alpha", true), site("b", "beta", true)}, drill: hostaccounts.DrillResult{Passed: true}}
}

// On add-only storage the night asks for the lock first, once, prunes
// nothing and tests a restore as ever. An answer that is not Locked, or
// none, stops no backup.
func TestANightOnAddOnlyStorage(t *testing.T) {
	for _, b := range []*fakeBroker{addOnlyBroker(hostaccounts.BackupLock{State: hostaccounts.Locked}), addOnlyBroker(hostaccounts.BackupLock{State: hostaccounts.NotLocked}), addOnlyBroker(hostaccounts.BackupLock{State: hostaccounts.LockUnknown})} {
		if b.lock.State == hostaccounts.LockUnknown {
			b.lockErr = hostaccounts.ErrUnavailable
		}
		m, now := testManager(t, b)
		*now = now.Add(time.Hour)
		// A website that is busy makes the night go on in the next minute.
		if _, err := m.begin(strings.Repeat("b", 32), "restore", "admin"); err != nil {
			t.Fatal(err)
		}
		m.RunDue(context.Background(), *now)
		m.mu.Lock()
		delete(m.running, strings.Repeat("b", 32))
		m.mu.Unlock()
		m.RunDue(context.Background(), *now)
		want := []string{"lock check scheduler", "backup a [alpha_wp] scheduler", "backup b [beta_shop,beta_wp] scheduler", "drill a"}
		if !slices.Equal(b.calls, want) {
			t.Fatalf("%s:\n got %q\nwant %q", b.lock.State, b.calls, want)
		}
		if got := m.Server(); got.LastPrune != nil {
			t.Fatalf("a clean-up that did not run is shown: %+v", got.LastPrune)
		}
		// On ordinary storage the next night cleans up, in the same week.
		b.calls, b.target = nil, &hostaccounts.BackupTarget{Host: "backup.example.com", Port: 22, User: "sifruno", Path: "/srv/sftp"}
		*now = now.Add(24 * time.Hour)
		m.RunDue(context.Background(), *now)
		if !slices.Equal(b.calls, []string{"backup a [alpha_wp] scheduler", "backup b [beta_shop,beta_wp] scheduler", "prune"}) {
			t.Fatalf("SFTP again: %q", b.calls)
		}
	}
}

// A nightly check that could not run, or did not get through, is tried again
// the same night, half an hour apart and three times in all, also once the
// night's backups have ended. One that said locked or not locked is not.
func TestANightlyLockCheckThatFailedIsTriedAgain(t *testing.T) {
	checks := func(b *fakeBroker) (n int) {
		for _, c := range b.calls {
			if c == "lock check scheduler" {
				n++
			}
		}
		return n
	}
	night := func(t *testing.T, b *fakeBroker, minutes int, at func(minute int)) *Manager {
		t.Helper()
		m, now := testManager(t, b)
		*now = now.Add(time.Hour)
		for i := range minutes {
			at(i)
			m.RunDue(context.Background(), *now)
			*now = now.Add(time.Minute)
		}
		return m
	}
	lost := hostaccounts.BackupLock{State: hostaccounts.LockUnknown, Why: "timeout"}

	b := addOnlyBroker(lost)
	night(t, b, 30, func(int) {})
	if checks(b) != 1 {
		t.Fatalf("%d checks in the first half hour", checks(b))
	}
	b = addOnlyBroker(lost)
	night(t, b, 240, func(int) {})
	if checks(b) != 3 {
		t.Fatalf("%d checks in four hours, want 3", checks(b))
	}
	// The helper did not answer at first, and then did.
	b = addOnlyBroker(hostaccounts.BackupLock{State: hostaccounts.Locked})
	night(t, b, 240, func(i int) {
		b.lockErr = nil
		if i < 10 {
			b.lockErr = hostaccounts.ErrUnavailable
		}
	})
	if checks(b) != 2 {
		t.Fatalf("%d checks, want one again after the helper is back", checks(b))
	}
	for _, state := range []string{hostaccounts.Locked, hostaccounts.NotLocked} {
		b = addOnlyBroker(hostaccounts.BackupLock{State: state})
		night(t, b, 240, func(int) {})
		if checks(b) != 1 {
			t.Fatalf("%s: %d checks", state, checks(b))
		}
	}
	// The storage is an ordinary one by then.
	b = addOnlyBroker(lost)
	night(t, b, 240, func(i int) {
		if i == 10 {
			b.target = &hostaccounts.BackupTarget{Host: "backup.example.com", Port: 22, User: "sifruno", Path: "/srv/sftp"}
		}
	})
	if checks(b) != 1 {
		t.Fatalf("SFTP by then: %d checks", checks(b))
	}
}

// A backup that did not reach add-only storage says what such storage needs,
// and that nothing was backed up.
func TestAJobThatDidNotReachAddOnlyStorage(t *testing.T) {
	for _, addOnly := range []bool{true, false} {
		b := addOnlyBroker(hostaccounts.BackupLock{State: hostaccounts.Locked})
		b.target.AppendOnly = addOnly
		b.backupErr = &hostaccounts.BackupError{Step: "connect", Detail: "Connection refused"}
		m, _ := testManager(t, b)
		if _, err := m.BackUpNow(t.Context(), b.accounts[0], "admin"); err != nil {
			t.Fatal(err)
		}
		m.Wait()
		got := m.Site(b.accounts[0].ID).LastBackup
		if got == nil || got.Status != "failed" || !strings.Contains(got.Message, "so nothing was backed up") || strings.Contains(got.Message, "rclone is at /usr/bin/rclone") != addOnly {
			t.Fatalf("add-only %v: %+v", addOnly, got)
		}
	}
}

func TestCheckLockNow(t *testing.T) {
	b := addOnlyBroker(hostaccounts.BackupLock{State: hostaccounts.Locked})
	m, _ := testManager(t, b)
	got, err := m.CheckLock(context.Background(), "admin")
	if err != nil || got.Lock.State != hostaccounts.Locked || !slices.Equal(b.calls, []string{"lock check admin"}) {
		t.Fatalf("got %+v %v %q", got, err, b.calls)
	}
}

// Every word the helper gives has a sentence of its own, and none but
// Locked says that the backups cannot be deleted.
func TestExplainLock(t *testing.T) {
	seen := map[string]string{}
	for why, state := range map[string]string{"": hostaccounts.Locked,
		"sftp": hostaccounts.NotLocked, "command": hostaccounts.NotLocked, "deleted": hostaccounts.NotLocked, "overwritten": hostaccounts.NotLocked, "not_refused": hostaccounts.NotLocked, "home": hostaccounts.NotLocked, "folder": hostaccounts.NotLocked, "root": hostaccounts.NotLocked,
		"connect": hostaccounts.LockUnknown, "timeout": hostaccounts.LockUnknown, "answer": hostaccounts.LockUnknown, "old": hostaccounts.LockUnknown, "never": hostaccounts.LockUnknown, "tools": hostaccounts.LockUnknown} {
		message, details := ExplainLock(hostaccounts.BackupLock{State: state, Why: why, Detail: "ssh said so\n"})
		if other, twice := seen[message]; twice || message == "" || details != "ssh said so" {
			t.Errorf("%s and %s: %q %q", why, other, message, details)
		}
		seen[message] = why
		if strings.Contains(message, "cannot delete the backups") != (state == hostaccounts.Locked) {
			t.Errorf("%s: %q", why, message)
		}
		if state == hostaccounts.LockUnknown && !strings.Contains(message, "does not know it") && !strings.Contains(message, "no longer takes it for true") {
			t.Errorf("%s does not say it is not known: %q", why, message)
		}
	}
}

func TestExplainAddOnlyStorage(t *testing.T) {
	for _, c := range []struct {
		err  error
		kind string
		want string
	}{
		{&hostaccounts.BackupError{Step: "not_locked", Detail: "sftp: the storage server gave this server's key SFTP"}, "backup" + AddOnly, "This storage was not saved, because it is not locked. This server's key still opens SFTP"},
		{&hostaccounts.BackupError{Step: "not_locked", Detail: "deleted: answered with OK (200)"}, "open" + AddOnly, "let this server delete a file it had made for this check"},
		{&hostaccounts.BackupError{Step: "connect", Detail: "rclone: No such file or directory"}, "storage" + AddOnly, "so nothing changed. "},
		{&hostaccounts.BackupError{Step: "connect", Detail: "rclone: No such file or directory"}, "backup" + AddOnly, "that rclone is at /usr/bin/rclone"},
		{&hostaccounts.BackupError{Step: "connect", Detail: "Connection refused"}, "restore" + AddOnly, "so the site was not changed. "},
		{&hostaccounts.BackupError{Step: "connect", Detail: "Connection refused"}, "storage" + AddOnly, "If that server runs Sifruno too"},
		{&hostaccounts.BackupError{Step: "not_locked", Detail: "sftp: the storage server gave this server's key SFTP"}, "storage" + AddOnly, "If that server runs Sifruno too"},
		{&hostaccounts.BackupError{Step: "not_locked", Detail: "home: the storage has the login file /home/sifbackup/.profile"}, "storage" + AddOnly, "a folder that holds only the backups"},
		{&hostaccounts.BackupError{Step: "not_locked", Detail: "folder: /home/sifbackup is, or may hold, a home"}, "storage" + AddOnly, "such as /srv/backups/this-server"},
		{&hostaccounts.BackupError{Step: "not_locked", Detail: "root: the backup user on the storage server is root"}, "storage" + AddOnly, "a user for the backups alone"},
		{&hostaccounts.BackupError{Step: "connect", Detail: "Connection refused"}, "open" + AddOnly, "that rclone is at /usr/bin/rclone"},
		{&hostaccounts.BackupError{Step: "connect", Detail: "Connection refused"}, "backup", "The panel could not reach the backup storage server, so nothing was backed up."},
		{&hostaccounts.BackupError{Step: "password"}, "open" + AddOnly, "The password you gave does not open the backups in that folder"},
		{&hostaccounts.BackupError{Step: "locked"}, "prune", "They are removed on the storage server itself"},
		{&hostaccounts.BackupError{Step: "plain"}, "password", "ordinary SFTP one"},
		{hostaccounts.ErrNotFound, "open" + AddOnly, "The Panel helper cannot open old backups"},
	} {
		if got, _, _ := Explain(c.err, c.kind); !strings.Contains(got, c.want) {
			t.Errorf("%v as %q: %q", c.err, c.kind, got)
		}
	}
}
