package sitebackups

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"sifruno/internal/hostaccounts"
)

// packer stands in for panelstate.State.
type packer struct {
	packed, removed int
	there           bool
	err             error
}

func (p *packer) Pack() error {
	p.packed++
	if p.err == nil {
		p.there = true
	}
	return p.err
}
func (p *packer) Remove() error {
	p.removed++
	p.there = false
	return nil
}

func TestNightBeginsWithTheServersOwnSettings(t *testing.T) {
	own := &packer{there: true}
	b := &fakeBroker{configured: true, accounts: []hostaccounts.Account{site("a", "alpha", true)}, drill: hostaccounts.DrillResult{Passed: true}}
	b.during = func(id string) {
		if id == "server" && !own.there {
			t.Error("the broker was asked before the panel packed its state")
		}
	}
	m, now := testManager(t, b)
	if err := m.SetServerState(own); err != nil || own.there {
		t.Fatalf("what a stopped panel left stayed: %v", err)
	}
	ctx := context.Background()
	if got := m.Server().ServerCopies; got.Last != nil || got.LastGood != nil || got.RunningSince != nil {
		t.Fatalf("before the first night: %+v", got)
	}
	*now = now.Add(31 * time.Minute)
	m.RunDue(ctx, *now)
	if !slices.Equal(b.calls, []string{"server copy scheduler", "backup a [alpha_wp] scheduler", "prune", "drill a"}) {
		t.Fatalf("first night %q", b.calls)
	}
	good := m.Server().ServerCopies
	if good.Last == nil || good.Last.Status != "succeeded" || good.Last.Bytes != 4096 || good.Last.Snapshot != strings.Repeat("c", 64) || good.LastGood == nil || *good.LastGood != *good.Last || own.there {
		t.Fatalf("after the first night: %+v", good)
	}
	m.RunDue(ctx, now.Add(time.Hour))
	if own.packed != 1 {
		t.Fatalf("copied %d times in one night", own.packed)
	}
	// A failed copy says why, keeps the last good one, and holds up no site.
	b.calls = nil
	b.copyErr = &hostaccounts.BackupError{Step: "connect", Detail: "no route to host"}
	*now = now.Add(24 * time.Hour)
	m.RunDue(ctx, *now)
	failed := m.Server().ServerCopies
	if !slices.Equal(b.calls, []string{"server copy scheduler", "backup a [alpha_wp] scheduler"}) || failed.Last.Status != "failed" || failed.Last.Step != "connect" || !strings.Contains(failed.Last.Message, "so nothing was copied") || *failed.LastGood != *good.Last || own.there {
		t.Fatalf("a failed night: %q %+v", b.calls, failed.Last)
	}
	// Both survive a restart, and the night does not copy again.
	again, err := Open(m.path, b, fakeRegistry{})
	if err != nil {
		t.Fatal(err)
	}
	again.loc, again.now = time.UTC, m.now
	if err := again.SetServerState(own); err != nil {
		t.Fatal(err)
	}
	b.calls = nil
	again.RunDue(ctx, *now)
	if got := again.Server().ServerCopies; len(b.calls) != 0 || got.Last == nil || got.Last.Status != "failed" || got.LastGood == nil {
		t.Fatalf("after a restart: %q %+v", b.calls, got)
	}
}

// The panel stops while the copy runs: it is made again when it is back,
// and the websites were not begun.
func TestInterruptedServerCopyIsMadeAgain(t *testing.T) {
	b := &fakeBroker{configured: true, hang: "server", accounts: []hostaccounts.Account{site("a", "alpha", true)}, drill: hostaccounts.DrillResult{Passed: true}}
	m, now := testManager(t, b)
	own := &packer{}
	if err := m.SetServerState(own); err != nil {
		t.Fatal(err)
	}
	*now = now.Add(31 * time.Minute)
	ctx, stop := context.WithCancel(context.Background())
	b.during = func(string) { stop() }
	m.RunDue(ctx, *now)
	if !slices.Equal(b.calls, []string{"server copy scheduler"}) {
		t.Fatalf("while stopping: %q", b.calls)
	}
	b.calls, b.hang, b.during = nil, "", nil
	m.RunDue(context.Background(), *now)
	if len(b.calls) < 2 || b.calls[0] != "server copy scheduler" || b.calls[1] != "backup a [alpha_wp] scheduler" || m.Server().ServerCopies.Last.Status != "succeeded" {
		t.Fatalf("when back: %q", b.calls)
	}
	// One that hangs is given up, and the websites go on.
	*now = now.Add(24 * time.Hour)
	b.calls, b.hang, m.siteLimit = nil, "server", 20*time.Millisecond
	m.RunDue(context.Background(), *now)
	if !slices.Equal(b.calls, []string{"server copy scheduler", "backup a [alpha_wp] scheduler"}) || m.Server().ServerCopies.Last.Status != "failed" {
		t.Fatalf("a hanging copy: %q", b.calls)
	}
}

func TestCopyServerNow(t *testing.T) {
	b := &fakeBroker{configured: true}
	m, _ := testManager(t, b)
	if err := m.CopyServerNow("local-operator"); err == nil {
		t.Fatal("copied with nothing to pack")
	}
	own := &packer{}
	if err := m.SetServerState(own); err != nil {
		t.Fatal(err)
	}
	gate := make(chan struct{})
	b.during = func(string) { <-gate }
	if err := m.CopyServerNow("local-operator"); err != nil {
		t.Fatal(err)
	}
	if got := m.Server().ServerCopies; got.RunningSince == nil {
		t.Fatal("a running copy does not show")
	}
	if err := m.CopyServerNow("local-operator"); !errors.Is(err, ErrBusy) {
		t.Fatalf("a second copy: %v", err)
	}
	close(gate)
	m.Wait()
	if got := m.Server().ServerCopies; got.RunningSince != nil || got.Last == nil || got.Last.Status != "succeeded" || got.Last.Actor != "local-operator" {
		t.Fatalf("after it: %+v", got)
	}
	// The panel's own failure is a failed copy too: the broker is not asked.
	b.calls = nil
	for _, c := range []struct {
		err          error
		step, detail string
	}{
		{errors.New("open operator/access.key: permission denied"), "state", "open operator/access.key: permission denied"},
		{&hostaccounts.BackupError{Step: "space", Detail: "The copy needs 2 GiB."}, "space", "The copy needs 2 GiB."},
	} {
		own.err = c.err
		if err := m.CopyServerNow("local-operator"); err != nil {
			t.Fatal(err)
		}
		m.Wait()
		if got := m.Server().ServerCopies; len(b.calls) != 0 || got.Last.Status != "failed" || got.Last.Step != c.step || got.Last.Detail != c.detail || !strings.Contains(got.Last.Message, "nothing was copied") || got.LastGood == nil {
			t.Fatalf("a failed pack: %q %+v", b.calls, got.Last)
		}
	}
}

// The copies made so far are in the storage they were made to: once backups
// go to another one, the page must not say this server's settings are safe
// there, and the night makes a copy there, also tonight.
func TestOtherStorageHasNoServerCopy(t *testing.T) {
	ctx := context.Background()
	first := hostaccounts.BackupTargetInput{Host: "one.example.test", Port: 22, User: "backup", Path: "/srv/backups", KnownHosts: "ssh-ed25519 AAAA"}
	set := func(change func(*hostaccounts.BackupTargetInput)) func(*Manager) error {
		return func(m *Manager) error {
			in := first
			change(&in)
			_, err := m.SetTarget(ctx, in, "admin")
			return err
		}
	}
	open := func(host string, replace bool) func(*Manager) error {
		return func(m *Manager) error {
			_, err := m.OpenTarget(ctx, hostaccounts.BackupOpenInput{Host: host, Port: 22, User: "backup", Path: "/srv/backups", Replace: replace}, "admin")
			return err
		}
	}
	nothing := func(*fakeBroker) {}
	for name, c := range map[string]struct {
		broker func(*fakeBroker)
		change func(*Manager) error
		kept   bool
	}{
		"another host":               {nothing, set(func(in *hostaccounts.BackupTargetInput) { in.Host = "two.example.test" }), false},
		"another port":               {nothing, set(func(in *hostaccounts.BackupTargetInput) { in.Port = 2222 }), false},
		"another user":               {nothing, set(func(in *hostaccounts.BackupTargetInput) { in.User = "other" }), false},
		"another folder":             {nothing, set(func(in *hostaccounts.BackupTargetInput) { in.Path = "/srv/other" }), false},
		"a new host key":             {nothing, set(func(in *hostaccounts.BackupTargetInput) { in.KnownHosts = "ssh-ed25519 BBBB" }), true},
		"the folder was emptied":     {func(b *fakeBroker) { b.madeNew = true }, set(func(*hostaccounts.BackupTargetInput) {}), false},
		"it was not known":           {func(b *fakeBroker) { b.statusErr = errors.New("no answer") }, set(func(*hostaccounts.BackupTargetInput) {}), false},
		"a refused change":           {func(b *fakeBroker) { b.openErr = hostaccounts.ErrConflict }, set(func(in *hostaccounts.BackupTargetInput) { in.Host = "two.example.test" }), true},
		"another host's old ones":    {nothing, open("two.example.test", false), false},
		"the same storage opened":    {nothing, open(first.Host, false), true},
		"the same, other password":   {nothing, open(first.Host, true), false},
		"a password that is refused": {func(b *fakeBroker) { b.openErr = &hostaccounts.BackupError{Step: "password"} }, open("two.example.test", true), true},
	} {
		t.Run(name, func(t *testing.T) {
			b := &fakeBroker{configured: true, accounts: []hostaccounts.Account{site("a", "alpha", true)}}
			m, now := testManager(t, b)
			if err := m.SetServerState(&packer{}); err != nil {
				t.Fatal(err)
			}
			if err := set(func(*hostaccounts.BackupTargetInput) {})(m); err != nil {
				t.Fatal(err)
			}
			*now = now.Add(31 * time.Minute)
			if !m.nightlyServerCopy(ctx, "2026-03-02") || m.Server().ServerCopies.LastGood == nil {
				t.Fatal("no copy to begin with")
			}
			c.broker(b)
			err := c.change(m)
			if refused := b.openErr != nil; refused != (err != nil) {
				t.Fatal(err)
			}
			again, err := Open(m.path, b, fakeRegistry{})
			if err != nil {
				t.Fatal(err)
			}
			for _, m := range []*Manager{m, again} {
				if got := m.Server().ServerCopies; (got.Last != nil) != c.kept || (got.LastGood != nil) != c.kept {
					t.Fatalf("after the change: %+v", got)
				}
			}
			b.calls = nil
			m.nightlyServerCopy(ctx, "2026-03-02")
			if copied := len(b.calls) == 1; copied == c.kept {
				t.Fatalf("the same night then ran %q", b.calls)
			}
		})
	}
}

// Every way a copy can fail says so in words about the copy, not about a
// website.
func TestExplainServerCopy(t *testing.T) {
	errs := []error{hostaccounts.ErrConflict, hostaccounts.ErrInvalid, hostaccounts.ErrNotFound, hostaccounts.ErrRecovery, hostaccounts.ErrUnavailable, errors.New("context deadline exceeded")}
	for _, step := range []string{"target", "connect", "password", "repository", "space", "state", "backup"} {
		errs = append(errs, &hostaccounts.BackupError{Step: step, Detail: "The copy needs 3 GiB of disk while it is made."}, &hostaccounts.BackupError{Step: step, Detail: "Fatal: unable to open repository"})
	}
	for _, err := range errs {
		message, _, _ := Explain(err, "server")
		if !strings.HasSuffix(message, ".") || strings.Contains(message, "site") {
			t.Errorf("%v: %q", err, message)
		}
	}
}
