package hostaccounts

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// How a change of an app ends when something else happens meanwhile, or when it
// cannot be ended at all.

// slowContainers are fakeContainers that call the test in the middle of a
// change, and refuse to start or write anything once the context is over, as
// linuxContainers does.
type slowContainers struct {
	*fakeContainers
	onListens func()
}

func (h *slowContainers) Listens(ctx context.Context, uid, port int, since time.Time, limit time.Duration) error {
	if h.onListens != nil {
		h.onListens()
	}
	if ctx.Err() != nil {
		return ErrUnavailable
	}
	return h.fakeContainers.Listens(ctx, uid, port, since, limit)
}

func (h *slowContainers) Install(ctx context.Context, b containerBox, c containerSettings) error {
	if ctx.Err() != nil {
		return ErrUnavailable
	}
	return h.fakeContainers.Install(ctx, b, c)
}

func (h *slowContainers) Start(ctx context.Context, uid int, wait bool) error {
	if ctx.Err() != nil {
		return ErrUnavailable
	}
	return h.fakeContainers.Start(ctx, uid, wait)
}

func otherApp(revision uint64) ContainerInput {
	return ContainerInput{Image: "docker.io/library/other:1", Port: 80, Command: []string{}, Env: []ContainerEnv{{Name: "SECRET_KEY"}}, ExpectedRevision: revision, Reason: "x"}
}

func endedAt(t *testing.T, err error, step string) {
	t.Helper()
	var failed *ContainerError
	if !errors.As(err, &failed) || failed.Step != step {
		t.Fatalf("the change ended with %v, not at %q", err, step)
	}
}

// The same plan with another name is no change of the limits, so it is allowed
// while a new image starts. It must not write the old image's units back.
func TestContainerPlanNameDuringAChange(t *testing.T) {
	s, _, c, r := containerStore(t)
	first := setApp(t, s, r).Revision
	id, named := r.Account.ID, false
	s.containers = &slowContainers{fakeContainers: c, onListens: func() {
		if _, err := s.setPlan(context.Background(), id, PlanInput{Plan: "other-name", ExpectedRevision: recordFor(t, s, id).Account.Revision, Reason: "x"}, "test operator"); err != nil {
			t.Fatal(err)
		}
		named = true
	}}
	got, err := s.SetContainer(context.Background(), id, otherApp(first), "test operator")
	if err != nil || !named || recordFor(t, s, id).Account.Plan != "other-name" {
		t.Fatal(err, named)
	}
	if unit := c.units[r.Account.UID]; got.ImageID != newImageID || unit.ImageID != newImageID || unit.Env != s.apps[id].Settings.Env {
		t.Fatalf("the app is %.4s, its unit %+v", got.ImageID, unit)
	}
}

// Another account's operation is left unfinished while the new app starts: the
// web server's config cannot change now, and nothing did yet.
func TestContainerIsPutBackWhenEveryChangeIsHeldUp(t *testing.T) {
	for name, had := range map[string]bool{"a first setup": false, "a change": true} {
		s, f, c, r := containerStore(t)
		id, uid := r.Account.ID, r.Account.UID
		in := appInput(0)
		if had {
			in = otherApp(setApp(t, s, r).Revision)
		}
		other := createFixtureNamed(t, s, "secondacct", "second.test")
		s.containers = &slowContainers{fakeContainers: c, onListens: func() {
			f.failure = "state-after"
			if _, err := s.setState(context.Background(), other.ID, StateInput{State: "suspended", ExpectedRevision: other.Revision, Reason: "x"}, "test operator"); !errors.Is(err, ErrRecovery) {
				t.Fatal(name, err)
			}
			f.failure = ""
		}}
		if _, err := s.SetContainer(context.Background(), id, in, "test operator"); !errors.Is(err, ErrRecovery) {
			t.Fatal(name, err)
		}
		got, err := s.Container(context.Background(), id)
		if err != nil || got.SetUp != had || got.Working != "" || got.Unfinished != "" || c.running[uid] != had {
			t.Fatalf("%s: %+v, %v, runs %v", name, got, err, c.running[uid])
		}
		if had && (got.ImageID != appImageID || c.units[uid].ImageID != appImageID) {
			t.Fatalf("%s: %+v, units %+v", name, got, c.units)
		}
	}
}

// Another website's change can write the site list between the moment a removal
// is recorded and its own turn. The app has its domain then, and has it still
// when the removal is refused.
func TestContainerKeepsItsDomainWhenARemovalIsRefused(t *testing.T) {
	ctx := context.Background()
	for name, tc := range map[string]struct {
		held    bool   // another account's operation is left unfinished
		then    string // what the web server does with the removal
		refused func(error) bool
	}{
		"held up by an unfinished operation": {true, "", func(err error) bool { return errors.Is(err, ErrRecovery) }},
		"refused by the web server":          {false, "sites-reject", func(err error) bool { return stepOf(err) == StepWeb }},
	} {
		s, f, c, r := containerStore(t)
		id := r.Account.ID
		revision := setApp(t, s, r).Revision
		shown := f.serves(id)
		other := createFixtureNamed(t, s, "secondacct", "second.test")
		work, begun, app, err := s.beginContainer(ctx, id, "remove", revision, "test operator", "x")
		if err != nil {
			t.Fatal(name, err)
		}
		before := f.siteApplies
		if err := s.reloadWebServer(ctx); err != nil || f.siteApplies == before {
			t.Fatalf("%s: no render in between: %v", name, err)
		}
		if tc.held {
			f.failure = "state-after"
			if _, err := s.setState(ctx, other.ID, StateInput{State: "suspended", ExpectedRevision: other.Revision, Reason: "x"}, "test operator"); !errors.Is(err, ErrRecovery) {
				t.Fatal(name, err)
			}
		}
		f.failure = tc.then
		err = s.removeContainer(work, begun, app)
		s.endContainer(id)
		if !tc.refused(err) {
			t.Fatalf("%s: %v", name, err)
		}
		got, err := s.Container(ctx, id)
		if err != nil || !got.SetUp || got.Unfinished != "" || got.Status.State != "running" || !c.running[r.Account.UID] {
			t.Fatalf("%s: %+v, %v", name, got, err)
		}
		if shown == "" || f.serves(id) != shown {
			t.Errorf("%s: the page shows an app that runs, and the web server has %q for its domain", name, f.serves(id))
		}
	}
}

// What cannot be brought to an end is told as that, not as a change that runs,
// and the next change ends it.
func TestContainerUnfinishedChangeIsToldAndTriedAgain(t *testing.T) {
	ctx := context.Background()
	change := func(s *store, id, action string) (Container, error) {
		return s.ChangeContainer(ctx, id, ContainerChange{Action: action, ExpectedRevision: s.apps[id].Revision, Reason: "x"}, "test operator")
	}
	shows := func(t *testing.T, s *store, id, unfinished string, setUp bool) Container {
		t.Helper()
		got, err := s.Container(ctx, id)
		if err != nil || got.Working != "" || got.Unfinished != unfinished || got.SetUp != setUp || s.installing[id] {
			t.Fatalf("%+v, %v", got, err)
		}
		return got
	}
	t.Run("a removal", func(t *testing.T) {
		s, f, c, r := containerStore(t)
		setApp(t, s, r)
		id := r.Account.ID
		c.fail["uninstall"] = ErrUnavailable
		_, err := change(s, id, "remove")
		endedAt(t, err, StepUnfinished)
		shows(t, s, id, "remove", true)
		if f.serves(id) != "" {
			t.Fatal("the domain is still the app's")
		}
		// Nor does a resume bring an app back that is being removed.
		for _, state := range []string{"suspended", "active"} {
			if _, err := s.setState(ctx, id, StateInput{State: state, ExpectedRevision: recordFor(t, s, id).Account.Revision, Reason: "x"}, "test operator"); err != nil {
				t.Fatal(err)
			}
		}
		if c.running[r.Account.UID] {
			t.Fatal("the app came back with its account")
		}
		c.fail["uninstall"] = nil
		if _, err := change(s, id, "remove"); err != nil {
			t.Fatal(err)
		}
		shows(t, s, id, "", false)
		if len(c.records)+len(c.units)+len(c.env) != 0 {
			t.Fatalf("left %v %v", c.records, c.units)
		}
	})
	t.Run("a removal that is refused then", func(t *testing.T) {
		s, f, c, r := containerStore(t)
		setApp(t, s, r)
		id, uid := r.Account.ID, r.Account.UID
		c.fail["uninstall"] = ErrUnavailable
		_, err := change(s, id, "remove")
		endedAt(t, err, StepUnfinished)
		// The domain is public_html's already, also while it is tried again.
		_, _, _, err = s.beginContainer(ctx, id, "remove", s.apps[id].Revision, "test operator", "x")
		if err != nil || s.reloadWebServer(ctx) != nil || f.serves(id) != "" {
			t.Fatalf("a render in between gave the domain to %q, %v", f.serves(id), err)
		}
		s.endContainer(id)
		// Neither the same again nor
		// another change may say that it is the app's again, or take the app
		// away, when the web server refuses the site list.
		c.fail["uninstall"], f.failure = nil, "sites-reject"
		for _, action := range []string{"remove", "start"} {
			_, err := change(s, id, action)
			endedAt(t, err, StepUnfinished)
			shows(t, s, id, "remove", true)
			if _, has := c.units[uid]; !has {
				t.Fatalf("%s took the units away", action)
			}
		}
		f.failure = ""
		if err := s.reloadWebServer(ctx); err != nil || f.serves(id) != "" {
			t.Fatalf("another render gave the domain to %q, %v", f.serves(id), err)
		}
		// A start has nothing to start: the removal is done first.
		if _, err := change(s, id, "start"); !errors.Is(err, ErrConflict) {
			t.Fatal(err)
		}
		shows(t, s, id, "", false)
		if len(c.records)+len(c.units)+len(c.env) != 0 {
			t.Fatalf("left %v %v", c.records, c.units)
		}
	})
	t.Run("a setup, and its removal is refused", func(t *testing.T) {
		s, f, _, r := containerStore(t)
		id := r.Account.ID
		f.failure = "sites"
		_, err := s.SetContainer(ctx, id, appInput(0), "test operator")
		endedAt(t, err, StepUnfinished)
		// Whether the domain is the app's is not known, so this is not
		// "nothing changed".
		f.failure = "sites-reject"
		_, err = change(s, id, "remove")
		endedAt(t, err, StepUnfinished)
		shows(t, s, id, "remove", true)
		f.failure = ""
		if _, err := change(s, id, "remove"); err != nil || f.serves(id) != "" {
			t.Fatal(err, f.serves(id))
		}
		shows(t, s, id, "", false)
	})
	t.Run("a first setup", func(t *testing.T) {
		s, f, c, r := containerStore(t)
		id := r.Account.ID
		c.fail["listens"], c.fail["uninstall"] = &ContainerError{Step: StepPort}, ErrUnavailable
		_, err := s.SetContainer(ctx, id, appInput(0), "test operator")
		endedAt(t, err, StepUnfinished)
		now := shows(t, s, id, "set", false)
		// Still broken: told again, not taken for a new setup.
		_, err = s.SetContainer(ctx, id, appInput(now.Revision), "test operator")
		endedAt(t, err, StepUnfinished)
		c.fail["listens"], c.fail["uninstall"] = nil, nil
		if got, err := s.SetContainer(ctx, id, appInput(now.Revision), "test operator"); err != nil || !got.SetUp || f.serves(id) == "" {
			t.Fatalf("%+v, %v", got, err)
		}
		shows(t, s, id, "", true)
	})
	t.Run("the site list", func(t *testing.T) {
		s, f, c, r := containerStore(t)
		id := r.Account.ID
		f.failure = "sites"
		_, err := s.SetContainer(ctx, id, appInput(0), "test operator")
		endedAt(t, err, StepUnfinished)
		// The record has the app, and the web server's config may have it.
		shows(t, s, id, "set", true)
		f.failure = ""
		if got, err := change(s, id, "stop"); err != nil || got.Status.State != "stopped" || f.serves(id) == "" {
			t.Fatalf("%+v, %v, serves %q", got, err, f.serves(id))
		}
		shows(t, s, id, "", true)
		if c.running[r.Account.UID] {
			t.Fatal("it runs")
		}
	})
}

// The old app has time of its own to come back, however late the new one fails.
func TestContainerIsPutBackAfterTheTimeIsOver(t *testing.T) {
	s, _, c, r := containerStore(t)
	first := setApp(t, s, r).Revision
	id := r.Account.ID
	s.containers = &slowContainers{fakeContainers: c, onListens: func() {
		s.mu.Lock()
		s.containerWork[id].cancel()
		s.mu.Unlock()
	}}
	if _, err := s.SetContainer(context.Background(), id, otherApp(first), "test operator"); err == nil {
		t.Fatal("a change whose time is over is done")
	}
	got, err := s.Container(context.Background(), id)
	if err != nil || got.ImageID != appImageID || got.Status.State != "running" || got.Unfinished != "" || c.units[r.Account.UID].ImageID != appImageID {
		t.Fatalf("%+v, %v, units %+v", got, err, c.units)
	}
}

// A suspend and a delete do not wait for a download: they end it.
func TestContainerChangeGivesWayToSuspendAndDelete(t *testing.T) {
	ctx := context.Background()
	for name, had := range map[string]bool{"suspend a first setup": false, "suspend a change": true, "delete": true} {
		s, f, c, r := containerStore(t)
		id, uid := r.Account.ID, r.Account.UID
		in := appInput(0)
		if had {
			in = otherApp(setApp(t, s, r).Revision)
		}
		done, began := make(chan error, 1), make(chan struct{})
		c.onPull = func() {
			c.onPull = nil
			// One that is refused anyway, for its old revision, ends nothing.
			if _, err := s.setState(ctx, id, StateInput{State: "suspended", ExpectedRevision: 1 << 40, Reason: "x"}, "test operator"); !errors.Is(err, ErrConflict) || s.left(id) {
				t.Errorf("%s: an old page: %v", name, err)
			}
			go func() {
				close(began)
				now := recordFor(t, s, id)
				var err error
				if name == "delete" {
					_, err = s.delete(ctx, id, DeleteInput{ExpectedRevision: now.Account.Revision, Reason: "x"}, "test operator")
				} else {
					_, err = s.setState(ctx, id, StateInput{State: "suspended", ExpectedRevision: now.Account.Revision, Reason: "x"}, "test operator")
				}
				done <- err
			}()
			<-began
			for !s.left(id) {
				time.Sleep(time.Millisecond)
			}
		}
		c.fail["pull"] = ErrUnavailable // as one that was stopped
		_, err := s.SetContainer(ctx, id, in, "test operator")
		endedAt(t, err, StepLeft)
		if err := <-done; err != nil {
			t.Fatal(name, err)
		}
		if c.running[uid] || s.installing[id] || len(s.containerWork) != 0 {
			t.Fatalf("%s: runs %v, busy %v", name, c.running, s.installing)
		}
		if name == "delete" {
			if len(c.records)+len(c.units)+len(c.env)+len(s.apps) != 0 {
				t.Fatalf("the delete left %v %v", c.records, c.units)
			}
			continue
		}
		if got := recordFor(t, s, id); got.Account.State != "suspended" {
			t.Fatalf("%s: %+v", name, got.Account)
		}
		// The app from before comes back with the website.
		if _, err := s.setState(ctx, id, StateInput{State: "active", ExpectedRevision: recordFor(t, s, id).Account.Revision, Reason: "x"}, "test operator"); err != nil {
			t.Fatal(err)
		}
		if c.running[uid] != had || (f.serves(id) != "") != had || had && c.units[uid].ImageID != appImageID {
			t.Fatalf("%s: runs %v, units %+v", name, c.running, c.units)
		}
	}
}

// A program of the website's own can hold its app, so that it does not end.
// Whoever stops the app has the broker end that program too: this website's,
// and no other's.
func TestContainerStopsThoughTheWebsiteHoldsIt(t *testing.T) {
	ctx := context.Background()
	change := func(action string) func(*store, record) error {
		return func(s *store, r record) error {
			_, err := s.ChangeContainer(ctx, r.Account.ID, ContainerChange{Action: action, ExpectedRevision: s.apps[r.Account.ID].Revision, Reason: "x"}, "test operator")
			return err
		}
	}
	for name, stop := range map[string]func(*store, record) error{
		"stop":        change("stop"),
		"back to PHP": change("remove"),
		"suspend":     func(s *store, r record) error { _, err := suspend(s, r); return err },
		"delete": func(s *store, r record) error {
			_, err := s.delete(ctx, r.Account.ID, DeleteInput{ExpectedRevision: r.Account.Revision, Reason: "x"}, "test operator")
			return err
		},
		"broker's start": func(s *store, r record) error {
			c := s.apps[r.Account.ID]
			c.Stopped = true
			s.apps[r.Account.ID] = c
			return s.finishContainersAtStart(ctx)
		},
	} {
		s, f, c, r := containerStore(t)
		setApp(t, s, r)
		c.held, f.ended = true, nil
		if err := stop(s, recordFor(t, s, r.Account.ID)); err != nil || c.running[r.Account.UID] {
			t.Errorf("%s: %v, runs: %v", name, err, c.running)
		}
		if f.ended[r.Account.Username] == 0 || len(f.ended) != 1 {
			t.Errorf("%s: ended the processes of %v", name, f.ended)
		}
	}
}

// A restore writes over the files of app-data, which a running app has open.
func TestContainerStopsForARestoreOfItsFiles(t *testing.T) {
	ctx := context.Background()
	setup := func(t *testing.T) (*store, *fakeContainers, *fakeBackup, record) {
		s, _, c, r := containerStore(t)
		b := &fakeBackup{store: s}
		s.backup = b
		configureTarget(t, s)
		setApp(t, s, r)
		return s, c, b, recordFor(t, s, r.Account.ID)
	}
	restore := func(s *store, r record, files bool) error {
		_, err := s.restoreAccount(ctx, r.Account.ID, RestoreInput{ExpectedRevision: r.Account.Revision, Snapshot: strings.Repeat("d", 64), Files: files, Databases: []string{r.Account.Username + "_wp"}, Reason: "x"}, "test operator")
		return err
	}
	for name, stopped := range map[string]bool{"running": false, "stopped": true} {
		s, c, b, r := setup(t)
		id, uid, copied := r.Account.ID, r.Account.UID, 0
		if stopped {
			if _, err := s.ChangeContainer(ctx, id, ContainerChange{Action: "stop", ExpectedRevision: s.apps[id].Revision, Reason: "x"}, "test operator"); err != nil {
				t.Fatal(err)
			}
		}
		b.copying = func() {
			copied++
			if c.running[uid] {
				t.Errorf("%s: the app runs under the restore", name)
			}
		}
		if err := restore(s, r, true); err != nil || copied != 1 || c.running[uid] == stopped {
			t.Fatalf("%s: %v, %d copies, runs afterwards: %v", name, err, copied, c.running)
		}
		// A restore that failed part way brings it back as well.
		b.failRestore = &BackupError{Step: "copy"}
		if err := restore(s, r, true); err == nil || copied != 2 || c.running[uid] == stopped {
			t.Fatalf("%s: %v, %d copies, runs after a failed restore: %v", name, err, copied, c.running)
		}
	}
	// One of the databases alone leaves it running.
	s, c, b, r := setup(t)
	c.did = nil
	if err := restore(s, r, false); err != nil || len(c.did) != 0 {
		t.Fatalf("databases alone: %v, did %q", err, c.did)
	}
	// One file of app-data goes there in the same way; any other, and a copy
	// beside it, does not touch the app.
	for _, folder := range []string{"app-data", "app-data2", "public_html/app-data"} {
		if err := os.MkdirAll(filepath.Join(r.Account.Home, folder), 0750); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range []struct {
		path, copyAs, kind string
		stops              bool
	}{
		{"app-data/shop.db", "", "file", true},
		{"app-data", "", "folder", true},
		{"app-data/shop.db", "shop-old.db", "file", false},
		{"app-data2/shop.db", "", "file", false},
		{"public_html/app-data", "", "folder", false},
	} {
		c.did, b.kind = nil, f.kind
		if _, err := s.restoreBackupFile(ctx, r.Account.ID, restoreFileInput(r.Account, f.path, f.copyAs), "test operator"); err != nil {
			t.Fatal(f.path, err)
		}
		if f.stops != slices.Equal(c.did, []string{"stop", "install aaaa", "start false"}) || !f.stops && len(c.did) != 0 {
			t.Errorf("%s: did %q", f.path, c.did)
		}
	}
	// An app that cannot be stopped is not written under.
	b.copying, c.fail["stop"] = func() { t.Error("files went under a running app") }, ErrUnavailable
	var failed *BackupError
	if err := restore(s, r, true); !errors.As(err, &failed) || !strings.Contains(failed.Detail, "nothing was restored") || !c.running[r.Account.UID] {
		t.Fatalf("%v, runs %v", err, c.running)
	}
}

// An app whose website is half deleted, or half suspended, does not come back
// with the broker.
func TestContainerOfAHalfDeletedWebsiteStaysDown(t *testing.T) {
	ctx := context.Background()
	for failure, change := range map[string]func(*store, record) error{
		"after-userdel": func(s *store, r record) error {
			_, err := s.delete(ctx, r.Account.ID, DeleteInput{ExpectedRevision: r.Account.Revision, Reason: "x"}, "test operator")
			return err
		},
		"state-after": func(s *store, r record) error {
			_, err := suspend(s, r)
			return err
		},
	} {
		s, f, c, r := containerStore(t)
		setApp(t, s, r)
		id, uid := r.Account.ID, r.Account.UID
		f.failure = failure
		if err := change(s, recordFor(t, s, id)); !errors.Is(err, ErrRecovery) || recordFor(t, s, id).Pending == nil {
			t.Fatal(failure, err)
		}
		for _, running := range []bool{false, true} {
			c.did, c.running[uid] = nil, running
			s.apps = nil
			if err := s.loadContainers(); err != nil {
				t.Fatal(err)
			}
			if err := s.finishContainersAtStart(ctx); err != nil {
				t.Fatal(failure, err)
			}
			if c.running[uid] || slices.Contains(c.did, "start false") {
				t.Fatalf("%s: the app runs again: did %q", failure, c.did)
			}
		}
		// What is left of it stays for whoever ends the operation.
		if len(c.units) != 1 || len(s.apps) != 1 {
			t.Fatalf("%s: units %v, apps %v", failure, c.units, s.apps)
		}
	}
}
