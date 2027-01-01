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
		"sftp": hostaccounts.NotLocked, "command": hostaccounts.NotLocked, "deleted": hostaccounts.NotLocked, "overwritten": hostaccounts.NotLocked, "not_refused": hostaccounts.NotLocked,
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
		{&hostaccounts.BackupError{Step: "connect", Detail: "rclone: No such file or directory"}, "backup" + AddOnly, "that rclone is at /usr/bin/rclone"},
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
