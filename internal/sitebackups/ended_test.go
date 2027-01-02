package sitebackups

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"sifruno/internal/hostaccounts"
)

type toldKey struct{}

// Each backup and restore is told once when it ended, the backup before a
// restore or an update among them, with the values of the request that asked.
// A night that stops with the panel tells nothing of the website it leaves for
// later.
func TestEndedWithIsToldHowEachEnded(t *testing.T) {
	b := &wpBroker{fakeBroker: &fakeBroker{configured: true, accounts: []hostaccounts.Account{site("a", "alpha", true), site("b", "beta", true)}, drill: hostaccounts.DrillResult{Passed: true}}}
	home, _ := homes(200)
	m := updateManager(t, b, home)
	var told []string
	m.EndedWith(func(ctx context.Context, a hostaccounts.Account, r BackupResult) {
		if ctx.Err() != nil {
			t.Errorf("told with an ended context")
		}
		if got := m.Site(a.ID); r.Kind == "backup" && (got.LastBackup == nil || got.LastBackup.Status != r.Status) {
			t.Errorf("told before it was saved")
		}
		line := a.ID[:1] + " " + r.Kind + " " + r.Status + " " + r.Actor
		if who, _ := ctx.Value(toldKey{}).(string); who != "" {
			line += " for " + who
		}
		told = append(told, line)
	})
	want := func(what string, lines ...string) {
		t.Helper()
		m.Wait()
		if !slices.Equal(told, lines) {
			t.Fatalf("%s: told %q, want %q", what, told, lines)
		}
		told = nil
	}
	ctx, done := context.WithCancel(context.WithValue(context.Background(), toldKey{}, "a token"))
	done() // the request was answered
	a := site("a", "alpha", true)
	if _, err := m.BackUpNow(ctx, a, "admin"); err != nil {
		t.Fatal(err)
	}
	want("a backup", "a backup succeeded admin for a token")
	if _, err := m.UpdateWordPress(ctx, a, parts, "admin", 0); err != nil {
		t.Fatal(err)
	}
	want("an update", "a backup succeeded admin for a token")
	snap := hostaccounts.Snapshot{ID: strings.Repeat("d", 64), Databases: []string{"alpha_wp"}}
	if _, err := m.Restore(context.Background(), a, snap, "both", "customer:bakery", true); err != nil {
		t.Fatal(err)
	}
	want("a restore", "a backup succeeded customer:bakery", "a restore succeeded customer:bakery")
	b.backupErr = &hostaccounts.BackupError{Step: "connect", Detail: "Connection refused"}
	if _, err := m.Restore(context.Background(), a, snap, "both", "customer:bakery", true); err != nil {
		t.Fatal(err)
	}
	want("a restore whose backup failed", "a backup failed customer:bakery", "a restore failed customer:bakery")

	night := time.Date(2026, 11, 23, 3, 0, 0, 0, time.UTC)
	m.loc, m.now = time.UTC, func() time.Time { return night }
	running, stop := context.WithCancel(context.Background())
	b.during = func(id string) {
		if id[:1] == "b" {
			stop()
		}
	}
	m.RunDue(running, night)
	want("a night the panel stopped in", "a backup failed scheduler")
}
