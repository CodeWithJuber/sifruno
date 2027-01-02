package sitebackups

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"sifruno/internal/hostaccounts"
)

// wpBroker is a broker that can update WordPress.
type wpBroker struct {
	*fakeBroker
	updateErr error
	updated   []hostaccounts.UpdateWordPressInput
	// hold, when set, keeps the update running until it is closed.
	hold chan struct{}
}

func (b *wpBroker) UpdateWordPress(_ context.Context, id string, in hostaccounts.UpdateWordPressInput, actor string) (hostaccounts.UpdateWordPressResult, error) {
	b.record("update " + id[:1] + " " + actor)
	b.mu.Lock()
	b.updated = append(b.updated, in)
	b.mu.Unlock()
	if b.hold != nil {
		<-b.hold
	}
	if b.updateErr != nil {
		return hostaccounts.UpdateWordPressResult{}, b.updateErr
	}
	return hostaccounts.UpdateWordPressResult{Version: "6.8.1"}, nil
}

// homes answers the home page from a list, one status per ask, the last
// repeated; 0 is no answer.
func homes(statuses ...int) (HomeCheck, *int) {
	var mu sync.Mutex
	asked := 0
	return func(context.Context, string) (int, error) {
		mu.Lock()
		defer mu.Unlock()
		s := statuses[min(asked, len(statuses)-1)]
		asked++
		if s == 0 {
			return 0, errors.New("connection refused")
		}
		return s, nil
	}, &asked
}

func updateManager(t *testing.T, b *wpBroker, home HomeCheck) *Manager {
	t.Helper()
	m, err := Open(t.TempDir()+"/site-backups.json", b, fakeRegistry{"alpha": {"alpha_wp"}})
	if err != nil {
		t.Fatal(err)
	}
	m.SetHomeCheck(home, time.Millisecond)
	return m
}

var parts = WordPressParts{Core: true, Plugins: []string{"akismet"}}

func TestWordPressUpdateBacksUpFirst(t *testing.T) {
	b := &wpBroker{fakeBroker: &fakeBroker{configured: true}}
	home, asked := homes(200)
	m := updateManager(t, b, home)
	a := site("a", "alpha", true)
	started, err := m.UpdateWordPress(t.Context(), a, parts, "admin", 0)
	if err != nil || started.Kind != "update" {
		t.Fatalf("start: %+v %v", started, err)
	}
	m.Wait()
	if !slices.Equal(b.calls, []string{"backup a [alpha_wp] admin", "update a admin"}) {
		t.Fatalf("calls: %v", b.calls)
	}
	if in := b.updated[0]; in.ExpectedRevision != a.Revision || !in.Core || !slices.Equal(in.Plugins, parts.Plugins) || in.Themes != nil {
		t.Fatalf("update input: %+v", in)
	}
	s := m.Site(a.ID)
	u := s.LastUpdate
	if s.Running != nil || u == nil || u.Status != "succeeded" || u.Version != "6.8.1" || u.Snapshot != strings.Repeat("e", 64) || !strings.Contains(u.Message, "answers as it did before") {
		t.Fatalf("result: %+v", u)
	}
	if s.LastBackup == nil || s.LastBackup.Snapshot != u.Snapshot || *asked != 2 {
		t.Fatalf("the backup before it: %+v, home asked %d times", s.LastBackup, *asked)
	}
}

func TestWordPressUpdateNamesOnlyWhatWasUpdated(t *testing.T) {
	for _, tc := range []struct {
		parts   WordPressParts
		version string
		want    string
	}{
		{WordPressParts{Core: true}, "7.2", "WordPress was updated to 7.2"},
		{WordPressParts{Core: true}, "", "WordPress was updated"},
		{WordPressParts{Core: true, Plugins: []string{"a"}, Themes: []string{"b", "c"}}, "7.2", "WordPress was updated to 7.2, with 1 plugin and 2 themes"},
		{WordPressParts{Plugins: []string{"a", "b"}}, "7.2", "2 plugins were updated"},
		{WordPressParts{Plugins: []string{"a"}}, "7.2", "1 plugin was updated"},
		{WordPressParts{Themes: []string{"b"}}, "", "1 theme was updated"},
		{WordPressParts{Plugins: []string{"a"}, Themes: []string{"b"}}, "7.2", "1 plugin and 1 theme were updated"},
	} {
		if got := updatedWords(tc.parts, tc.version); got != tc.want {
			t.Errorf("%+v: %q, want %q", tc.parts, got, tc.want)
		}
	}
}

func TestWordPressUpdateStopsWithoutABackup(t *testing.T) {
	b := &wpBroker{fakeBroker: &fakeBroker{configured: true, backupErr: &hostaccounts.BackupError{Step: "space", Detail: "no space left"}}}
	home, _ := homes(200)
	m := updateManager(t, b, home)
	a := site("a", "alpha", true)
	if _, err := m.UpdateWordPress(t.Context(), a, parts, "admin", 0); err != nil {
		t.Fatal(err)
	}
	m.Wait()
	u := m.Site(a.ID).LastUpdate
	if len(b.updated) != 0 || u == nil || u.Status != "failed" || u.Snapshot != "" || !u.Unchanged || !strings.HasPrefix(u.Message, "Nothing was updated") || u.Step != "space" {
		t.Fatalf("a failed backup must stop the update: %v %+v", b.calls, u)
	}
	// Its customer reads why too: no step that only an admin can take, which
	// is under Technical details, as for a backup that failed by itself.
	if got := WebsiteResult(u); got.Message != "Nothing was updated, because the backup before the update failed. There is not enough free disk space on this server, so nothing was backed up." || got.Detail != adminFreeSpace+"\nno space left" || got.Step != "space" || u.Detail != "no space left" {
		t.Errorf("as the website's page shows it: %+v", got)
	}
}

func TestWordPressUpdateFailures(t *testing.T) {
	for name, tc := range map[string]struct {
		err      error
		homes    []int
		status   string
		step     string
		contains string
		// unchanged: nothing was updated, so the backup is not to be restored.
		unchanged bool
	}{
		"a step stopped":       {&hostaccounts.WordPressUpdateError{Step: "plugins", Detail: "Error: Only updated 0 of 1 plugins."}, []int{200}, "failed", "plugins", "while updating the plugins", false},
		"no WordPress":         {hostaccounts.ErrNotWordPress, []int{200}, "failed", "", "found no WordPress", true},
		"busy":                 {hostaccounts.ErrConflict, []int{200}, "failed", "", "was busy or changed", true},
		"invalid":              {hostaccounts.ErrInvalid, []int{200}, "failed", "", "refused the update as invalid", true},
		"no PHP for WP-CLI":    {hostaccounts.ErrUnavailable, []int{200}, "failed", "", "Whoever runs this server can", true},
		"no answer":            {errors.New("socket closed"), []int{200}, "failed", "", "cannot tell how far", false},
		"the home page broke":  {nil, []int{200, 500}, "failed", "home page", "no longer answers (HTTP 500)", false},
		"the home page is off": {nil, []int{200, 0}, "failed", "home page", "no longer answers (no answer)", false},
		"maintenance, then up": {nil, []int{200, 503, 200}, "succeeded", "", "answers as it did before", false},
		"down before already":  {nil, []int{500, 200}, "succeeded", "home page", "did not answer before the update either (HTTP 500)", false},
		"off before already":   {nil, []int{0}, "succeeded", "home page", "did not answer before the update either (no answer)", false},
		"a redirect to https":  {nil, []int{301}, "succeeded", "", "answers as it did before", false},
	} {
		b := &wpBroker{fakeBroker: &fakeBroker{configured: true}, updateErr: tc.err}
		home, asked := homes(tc.homes...)
		m := updateManager(t, b, home)
		a := site("a", "alpha", true)
		if _, err := m.UpdateWordPress(t.Context(), a, parts, "admin", 0); err != nil {
			t.Fatal(err)
		}
		m.Wait()
		u := m.Site(a.ID).LastUpdate
		// A home page that did not answer before is not asked again.
		if first := tc.homes[0]; tc.err == nil && (first == 0 || first >= 400) && *asked != 1 {
			t.Errorf("%s: home asked %d times", name, *asked)
		}
		if u == nil || u.Status != tc.status || u.Step != tc.step || u.Unchanged != tc.unchanged || !strings.Contains(u.Message, tc.contains) || u.Snapshot == "" {
			t.Errorf("%s: %+v", name, u)
		}
		// A customer reads it as well: nothing here is a step it cannot take.
		if strings.Contains(u.Message, "Panel helper") || strings.Contains(u.Message, "Run the installer") {
			t.Errorf("%s: words for an admin only: %s", name, u.Message)
		}
		// The error's own words stay under Technical details.
		if strings.Contains(u.Message, "connection refused") || (slices.Contains(tc.homes, 0) && !strings.Contains(u.Detail, "connection refused")) {
			t.Errorf("%s: the error is in the wrong place: %+v", name, u)
		}
		// The way back is named when something may have changed, and only then.
		if offers := strings.Contains(strings.ToLower(u.Message), "restore the backup"); tc.status == "failed" && offers == tc.unchanged {
			t.Errorf("%s: offers the backup %t: %s", name, offers, u.Message)
		}
	}
}

// The client says "unavailable" also when the account service went away while
// the update ran. That is no refusal, so the page names the way back.
func TestWordPressUpdateCutOffMayHaveChangedTheSite(t *testing.T) {
	b := &wpBroker{fakeBroker: &fakeBroker{configured: true}, updateErr: hostaccounts.ErrUnavailable}
	home, _ := homes(200)
	m := updateManager(t, b, home)
	now := time.Date(2027, 1, 2, 10, 0, 0, 0, time.UTC)
	m.now = func() time.Time { now = now.Add(refusedWithin); return now }
	a := site("a", "alpha", true)
	if _, err := m.UpdateWordPress(t.Context(), a, parts, "admin", 0); err != nil {
		t.Fatal(err)
	}
	m.Wait()
	if u := m.Site(a.ID).LastUpdate; u == nil || u.Status != "failed" || u.Unchanged || !strings.Contains(u.Message, "cannot tell how far") {
		t.Fatalf("%+v", u)
	}
}

// A customer's updates that made their backup are counted for 24 hours, also
// over a restart; one that did not, and an admin's, are not.
func TestWordPressUpdatesADay(t *testing.T) {
	b := &wpBroker{fakeBroker: &fakeBroker{configured: true}}
	home, _ := homes(200)
	m := updateManager(t, b, home)
	now := time.Date(2027, 1, 2, 10, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	m.now = clock
	a := site("a", "alpha", true)
	start := func(aDay int) error {
		_, err := m.UpdateWordPress(t.Context(), a, parts, "customer:alice", aDay)
		m.Wait()
		return err
	}
	b.backupErr = &hostaccounts.BackupError{Step: "connect"}
	for range 3 {
		if err := start(2); err != nil {
			t.Fatalf("after a failed backup: %v", err)
		}
	}
	b.backupErr = nil
	// It counts whatever came of the update itself.
	b.updateErr = hostaccounts.ErrConflict
	if err := start(2); err != nil {
		t.Fatal(err)
	}
	b.updateErr = nil
	now = now.Add(time.Hour)
	for _, aDay := range []int{0, 0, 2} {
		if err := start(aDay); err != nil {
			t.Fatal(err)
		}
	}
	refused := func(left time.Duration) {
		t.Helper()
		calls := len(b.calls)
		var often *TooManyUpdatesError
		if err := start(2); !errors.As(err, &often) || often.Left != left || len(b.calls) != calls {
			t.Errorf("want to wait %s: %v %+v, calls %v", left, err, often, b.calls[calls:])
		}
		if m.Site(a.ID).Running != nil {
			t.Error("a refusal left the site busy")
		}
	}
	refused(23 * time.Hour)
	again, err := Open(m.path, b, fakeRegistry{"alpha": {"alpha_wp"}})
	if err != nil {
		t.Fatal(err)
	}
	again.SetHomeCheck(home, time.Millisecond)
	again.now = clock
	m = again
	refused(23 * time.Hour)
	if err := start(0); err != nil {
		t.Errorf("an admin's: %v", err)
	}
	now = now.Add(23 * time.Hour)
	if err := start(2); err != nil {
		t.Errorf("a day after the first: %v", err)
	}
	refused(time.Hour)
}

// While an update runs, the site is busy: no backup, restore or drill, and
// so no nightly backup either, can start beside it.
func TestWordPressUpdateHoldsTheSite(t *testing.T) {
	b := &wpBroker{fakeBroker: &fakeBroker{configured: true}, hold: make(chan struct{})}
	home, _ := homes(200)
	m := updateManager(t, b, home)
	a := site("a", "alpha", true)
	if _, err := m.UpdateWordPress(t.Context(), a, parts, "admin", 0); err != nil {
		t.Fatal(err)
	}
	// Wait until the update itself has started, after its backup.
	for {
		b.mu.Lock()
		n := len(b.updated)
		b.mu.Unlock()
		if n == 1 {
			break
		}
		time.Sleep(time.Millisecond)
	}
	if _, err := m.BackUpNow(t.Context(), a, "admin"); !errors.Is(err, ErrBusy) {
		t.Fatalf("backup beside an update: %v", err)
	}
	if _, err := m.UpdateWordPress(t.Context(), a, parts, "admin", 0); !errors.Is(err, ErrBusy) {
		t.Fatalf("a second update: %v", err)
	}
	close(b.hold)
	m.Wait()
	if m.Site(a.ID).Running != nil {
		t.Fatal("the site stayed busy")
	}
}

func TestWordPressUpdateNeedsANewerBroker(t *testing.T) {
	m, _ := testManager(t, &fakeBroker{configured: true})
	if _, err := m.UpdateWordPress(t.Context(), site("a", "alpha", true), parts, "admin", 0); !errors.Is(err, ErrNoWordPressUpdate) {
		t.Fatalf("an old broker: %v", err)
	}
}

// The home page is asked of this machine's web server with the site's name,
// and a redirect is an answer, not followed.
// A website that sends everyone to https is asked there, on this machine:
// its redirect says nothing about whether its pages work.
func TestLoopbackSiteFollowsItsOwnHTTPS(t *testing.T) {
	status, asked := 200, []string{}
	secure := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.TLS.ServerName+" "+r.Host+r.URL.RequestURI())
		w.WriteHeader(status)
	}))
	defer secure.Close()
	to, plainly := "", 301
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if to != "" {
			w.Header().Set("Location", to)
		}
		w.WriteHeader(plainly)
	}))
	defer plain.Close()
	home := LoopbackSite(plain.Listener.Addr().String(), secure.Listener.Addr().String())
	for _, c := range []struct {
		name, to              string
		plain, secure, status int
		asked                 string
	}{
		{"its own https", "https://alpha.example/", 301, 200, 200, "alpha.example alpha.example/"},
		{"its own https fails", "https://alpha.example/", 301, 500, 500, "alpha.example alpha.example/"},
		{"its www name", "https://www.alpha.example/shop/?a=1", 302, 200, 200, "www.alpha.example www.alpha.example/shop/?a=1"},
		{"another host", "https://other.example/", 302, 500, 302, ""},
		{"another port", "https://alpha.example:8443/", 302, 500, 302, ""},
		{"another page over http", "/start", 302, 500, 302, ""},
		{"no redirect", "", 200, 500, 200, ""},
		{"no redirect, failing", "", 500, 200, 500, ""},
	} {
		to, plainly, status, asked = c.to, c.plain, c.secure, []string{}
		got, err := home(context.Background(), "alpha.example")
		if err != nil || got != c.status || strings.Join(asked, ",") != c.asked {
			t.Errorf("%s: %d %v, asked %q; want %d, %q", c.name, got, err, asked, c.status, c.asked)
		}
	}
	to, plainly = "https://alpha.example/", 301
	secure.Close()
	if got, err := home(context.Background(), "alpha.example"); HomeUp(got, err) {
		t.Fatalf("a website whose https does not answer is up: %d %v", got, err)
	}
}

// Before and after a change the page behind https is what counts. A server that
// has no certificate for the website fails none of its pages: whoever is in
// front of it has one.
func TestLoopbackChangedAsksBehindHTTPS(t *testing.T) {
	status := 200
	secure := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if status == 0 {
			panic(http.ErrAbortHandler) // it was asked, and broke off
		}
		w.WriteHeader(status)
	}))
	defer secure.Close()
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://"+r.Host+"/", http.StatusMovedPermanently)
	}))
	defer plain.Close()
	up := func(secure string) bool {
		return HomeUp(LoopbackChanged(plain.Listener.Addr().String(), secure)(context.Background(), "alpha.example"))
	}
	// httptest's certificate is signed by nobody this test trusts.
	if !up(secure.Listener.Addr().String()) {
		t.Error("a website with a self-signed certificate is down")
	}
	for _, status = range []int{500, 503, 0} {
		if up(secure.Listener.Addr().String()) {
			t.Errorf("a page that answers %d behind https is up", status)
		}
	}
	// A port that speaks no TLS, as without any certificate, and a closed one.
	if !up(plain.Listener.Addr().String()) {
		t.Error("a website without a certificate on this server is down")
	}
	gone := httptest.NewServer(nil)
	gone.Close()
	if !up(gone.Listener.Addr().String()) {
		t.Error("a website with no https on this server is down")
	}
	plain.Close()
	if up(secure.Listener.Addr().String()) {
		t.Error("a server that does not answer is up")
	}
}
