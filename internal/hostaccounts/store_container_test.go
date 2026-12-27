package hostaccounts

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"
)

// fakeContainers is a server's side of apps in containers, kept in memory.
// What the store did to it is in did, in order.
type fakeContainers struct {
	off, missing bool
	held         bool // by a program of the website: a stop has to end that too
	records      map[string]string
	env          map[string]map[string]string
	images       map[string]string // what a reference names at its registry now
	units        map[int]containerSettings
	level        map[int]AccountLimits
	running      map[int]bool
	did          []string
	fail         map[string]error // by the first word of did
	damaged      []string
	onPull       func()
}

func (f *fakeContainers) do(format string, args ...any) error {
	step := fmt.Sprintf(format, args...)
	f.did = append(f.did, step)
	word, _, _ := strings.Cut(step, " ")
	return f.fail[word]
}

func (f *fakeContainers) Offered() bool { return !f.off }
func (f *fakeContainers) Ready() error {
	if f.missing {
		return ErrContainersOff
	}
	return nil
}
func (f *fakeContainers) Records() ([]containerRecord, []string, error) {
	var out []containerRecord
	for _, raw := range f.records {
		var c containerRecord
		if err := json.Unmarshal([]byte(raw), &c); err != nil {
			return nil, nil, err
		}
		out = append(out, c)
	}
	return out, f.damaged, nil
}
func (f *fakeContainers) Save(c containerRecord) error {
	if err := f.fail["save"]; err != nil {
		return err
	}
	raw, err := json.Marshal(c)
	f.records[c.AccountID] = string(raw)
	return err
}
func (f *fakeContainers) EnvFile(id string, n uint64) string { return "/state/" + envKey(id, n) }
func envKey(id string, n uint64) string                      { return fmt.Sprintf("%s.env-%d", id, n) }
func (f *fakeContainers) SaveEnv(id string, n uint64, values map[string]string) error {
	f.env[envKey(id, n)] = maps.Clone(values)
	return f.do("env %d", n)
}
func (f *fakeContainers) Env(id string, n uint64) (map[string]string, error) {
	values, ok := f.env[envKey(id, n)]
	if !ok {
		return nil, ErrUnavailable
	}
	return values, nil
}
func (f *fakeContainers) KeepEnv(id string, n uint64) error {
	for key := range f.env {
		if strings.HasPrefix(key, id+".") && key != envKey(id, n) {
			delete(f.env, key)
		}
	}
	if n == 0 {
		delete(f.records, id)
	}
	return f.do("keep-env %d", n)
}
func (f *fakeContainers) Pull(_ context.Context, _ containerBox, image string) (string, error) {
	if f.onPull != nil {
		f.onPull()
	}
	if err := f.do("pull %s", image); err != nil {
		return "", err
	}
	id, ok := f.images[image]
	if !ok {
		return "", &ContainerError{Step: StepImageMissing}
	}
	return id, nil
}
func (f *fakeContainers) KeepImage(_ context.Context, _ containerBox, id string) error {
	return f.do("keep-image %.4s", id)
}
func (f *fakeContainers) Clear(_ context.Context, b containerBox) error {
	return f.do("clear %s", b.Home)
}
func (f *fakeContainers) Install(_ context.Context, b containerBox, s containerSettings) error {
	if err := f.do("install %.4s", s.ImageID); err != nil {
		return err
	}
	f.units[b.UID], f.level[b.UID] = s, b.Limits
	return nil
}
func (f *fakeContainers) Start(_ context.Context, uid int, wait bool) error {
	if err := f.do("start %v", wait); err != nil {
		return err
	}
	f.running[uid] = true
	return nil
}
func (f *fakeContainers) Stop(ctx context.Context, uid int, others func(context.Context) error) error {
	if err := f.do("stop"); err != nil {
		return err
	}
	if f.held && others(ctx) != nil {
		return ErrUnavailable
	}
	delete(f.running, uid)
	return nil
}
func (f *fakeContainers) Uninstall(ctx context.Context, uid int, others func(context.Context) error) error {
	if err := f.do("uninstall"); err != nil {
		return err
	}
	if f.held && others(ctx) != nil {
		return ErrUnavailable
	}
	delete(f.running, uid)
	delete(f.units, uid)
	return nil
}
func (f *fakeContainers) EndDownloads(context.Context) error { return f.do("end-downloads") }
func (f *fakeContainers) Sweep(_ context.Context, held map[int]bool) error {
	for uid := range f.units {
		if !held[uid] {
			delete(f.units, uid)
			delete(f.running, uid)
		}
	}
	return f.do("sweep")
}
func (f *fakeContainers) Status(_ context.Context, uid, port int) (ContainerStatus, error) {
	if f.running[uid] {
		return ContainerStatus{State: "running", Listens: true, Ports: []int{port}}, nil
	}
	return ContainerStatus{State: "stopped"}, nil
}
func (f *fakeContainers) Listens(context.Context, int, int, time.Time, time.Duration) error {
	return f.do("listens")
}
func (f *fakeContainers) Log(_ context.Context, uid int, since time.Time, lines int) ([]ContainerLogLine, error) {
	return []ContainerLogLine{{At: since, Text: "a line"}}, f.do("log")
}

const (
	appImage    = "docker.io/library/node:24-alpine"
	secretValue = "correct horse battery"
)

var appImageID, newImageID = strings.Repeat("aa", 32), strings.Repeat("bb", 32)

func containerStore(t *testing.T) (*store, *fakeNative, *fakeContainers, record) {
	t.Helper()
	s, f := webStore(t)
	r := liveFixture(t, s)
	c := &fakeContainers{records: map[string]string{}, env: map[string]map[string]string{}, images: map[string]string{appImage: appImageID, "docker.io/library/other:1": newImageID},
		units: map[int]containerSettings{}, level: map[int]AccountLimits{}, running: map[int]bool{}, fail: map[string]error{}}
	s.containers, s.apps = c, map[string]containerRecord{}
	return s, f, c, r
}

func appInput(revision uint64) ContainerInput {
	value := secretValue
	return ContainerInput{Image: appImage, Port: 3000, Command: []string{"node", "server.js"}, Env: []ContainerEnv{{Name: "SECRET_KEY", Value: &value}}, ExpectedRevision: revision, Reason: "Run the shop's app"}
}

func setApp(t *testing.T, s *store, r record) Container {
	t.Helper()
	got, err := s.SetContainer(context.Background(), r.Account.ID, appInput(0), "test operator")
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// serves is the app a website has in the config the web server got last.
func (f *fakeNative) serves(id string) string {
	for _, site := range f.sites {
		if site.Name == siteName(id) && site.App != nil {
			return site.App.Name
		}
	}
	return ""
}

func TestContainerTakesTheDomainOnlyWhenItListens(t *testing.T) {
	s, f, c, r := containerStore(t)
	id := r.Account.ID
	c.onPull = func() {
		// While the image comes down: the page can say so, and nothing else
		// changes the account.
		got, err := s.Container(context.Background(), id)
		if err != nil || got.SetUp || got.Working != "set" || got.WorkingImage != appImage {
			t.Errorf("during the download: %+v, %v", got, err)
		}
		if _, err := s.SetContainer(context.Background(), id, appInput(0), "test operator"); !errors.Is(err, ErrConflict) {
			t.Errorf("a second setup during the download: %v", err)
		}
		if f.serves(id) != "" {
			t.Error("the domain is the app's before it runs")
		}
	}
	got := setApp(t, s, r)
	c.onPull = nil
	want := []string{"env 1", "pull " + appImage, "install aaaa", "stop", "start true", "listens", "keep-env 1", "keep-image aaaa"}
	if !slices.Equal(c.did, want) {
		t.Fatalf("did %q", c.did)
	}
	if !got.SetUp || got.Image != appImage || got.ImageID != appImageID || got.Port != 3000 || got.Revision == 0 || got.Status.State != "running" || !slices.Equal(got.EnvNames, []string{"SECRET_KEY"}) || got.Working != "" {
		t.Fatalf("%+v", got)
	}
	name := f.serves(id)
	if len(name) != 32 || c.env[envKey(id, 1)]["SECRET_KEY"] != secretValue {
		t.Fatalf("name %q, env %v", name, c.env)
	}
	// Every other render of the server's config carries it too.
	if err := s.reloadWebServer(context.Background()); err != nil || f.serves(id) != name {
		t.Fatalf("after another render: %q, %v", f.serves(id), err)
	}
	// What the panel gets holds neither the values nor the secret name.
	raw, _ := json.Marshal(got)
	if strings.Contains(string(raw), secretValue) || strings.Contains(string(raw), name) {
		t.Fatalf("a secret in the answer %s", raw)
	}
	if strings.Contains(c.records[id], secretValue) {
		t.Fatal("a value in the record")
	}
}

// With its name a website's .htaccess can send a request to another website's
// app, so the name must not follow from anything a neighbour can see.
func TestContainerNameIsRandom(t *testing.T) {
	s, f, c, r := containerStore(t)
	setApp(t, s, r)
	first, shown := f.serves(r.Account.ID), s.apps[r.Account.ID].Revision
	c.did = nil
	if _, err := s.ChangeContainer(context.Background(), r.Account.ID, ContainerChange{Action: "remove", ExpectedRevision: shown, Reason: "x"}, "test operator"); err != nil {
		t.Fatal(err)
	}
	if f.serves(r.Account.ID) != "" || !slices.Equal(c.did, []string{"uninstall", "clear " + r.Account.Home, "keep-env 0"}) || len(c.records) != 0 || len(c.env) != 0 || len(c.units) != 0 {
		t.Fatalf("back to PHP: %q, left %v %v", c.did, c.records, c.env)
	}
	if got, err := s.Container(context.Background(), r.Account.ID); err != nil || got.SetUp || got.Revision != 0 || !got.Offered {
		t.Fatalf("%+v, %v", got, err)
	}
	setApp(t, s, r)
	second := f.serves(r.Account.ID)
	if first == second || len(second) != 32 {
		t.Fatalf("the same website, set up twice: %s and %s", first, second)
	}
	// A page that still shows the first app changes nothing of the second.
	if _, err := s.ChangeContainer(context.Background(), r.Account.ID, ContainerChange{Action: "stop", ExpectedRevision: shown, Reason: "x"}, "test operator"); !errors.Is(err, ErrConflict) || !c.running[r.Account.UID] {
		t.Fatalf("a stop for the app before this one: %v", err)
	}
	for what, known := range map[string]string{"ID": r.Account.ID, "user": r.Account.Username, "UID": fmt.Sprint(r.Account.UID), "domain": r.Account.Domain} {
		if strings.Contains(first+" "+second, known) {
			t.Errorf("the name holds the account's %s", what)
		}
	}
}

func TestContainerFirstSetupThatFailsLeavesNothing(t *testing.T) {
	for step, fail := range map[string]func(*fakeContainers, *fakeNative){
		StepImageMissing: func(c *fakeContainers, _ *fakeNative) { delete(c.images, appImage) },
		StepStart:        func(c *fakeContainers, _ *fakeNative) { c.fail["start"] = &ContainerError{Step: StepStart} },
		StepEnded: func(c *fakeContainers, _ *fakeNative) {
			c.fail["listens"] = &ContainerError{Step: StepEnded, Detail: "no such file"}
		},
		StepWeb: func(_ *fakeContainers, f *fakeNative) { f.failure = "sites-reject" },
	} {
		s, f, c, r := containerStore(t)
		fail(c, f)
		_, err := s.SetContainer(context.Background(), r.Account.ID, appInput(0), "test operator")
		var failed *ContainerError
		if !errors.As(err, &failed) || failed.Step != step {
			t.Fatalf("%s: %v", step, err)
		}
		f.failure = ""
		if len(c.records)+len(c.env)+len(c.units)+len(c.running)+len(s.apps) != 0 || s.installing[r.Account.ID] || !slices.Contains(c.did, "clear "+r.Account.Home) {
			t.Errorf("%s left %v %v %v %v", step, c.records, c.env, c.units, s.apps)
		}
		if err := s.reloadWebServer(context.Background()); err != nil || f.serves(r.Account.ID) != "" {
			t.Errorf("%s: the website is not back on public_html", step)
		}
		if strings.Contains(err.Error(), secretValue) {
			t.Errorf("%s: a value in the error", step)
		}
	}
}

func TestContainerChangeThatFailsPutsTheOldAppBack(t *testing.T) {
	s, f, c, r := containerStore(t)
	first := setApp(t, s, r).Revision
	id, name := r.Account.ID, f.serves(r.Account.ID)
	other := ContainerInput{Image: "docker.io/library/other:1", Port: 80, Env: []ContainerEnv{{Name: "SECRET_KEY"}, {Name: "MORE", Value: new(string)}}, ExpectedRevision: first, Reason: "x"}
	c.fail["listens"] = &ContainerError{Step: StepPort, Ports: []int{8080}}
	c.did = nil
	_, err := s.SetContainer(context.Background(), id, other, "test operator")
	var failed *ContainerError
	if !errors.As(err, &failed) || failed.Step != StepPort || !slices.Equal(failed.Ports, []int{8080}) {
		t.Fatal(err)
	}
	if want := []string{"env 2", "pull docker.io/library/other:1", "install bbbb", "stop", "start true", "listens", "install aaaa", "stop", "start true", "keep-env 1", "keep-image aaaa"}; !slices.Equal(c.did, want) {
		t.Fatalf("did %q", c.did)
	}
	got, err := s.Container(context.Background(), id)
	if err != nil || got.Image != appImage || got.Revision != first || got.Working != "" || c.units[r.Account.UID].Env != 1 || f.serves(id) != name {
		t.Fatalf("%+v, %v, units %+v", got, err, c.units)
	}
	// An image that cannot be downloaded does not even interrupt it.
	missing := other
	missing.Image, c.did = "docker.io/library/missing:1", nil
	if _, err = s.SetContainer(context.Background(), id, missing, "test operator"); !errors.As(err, &failed) || failed.Step != StepImageMissing || !slices.Equal(c.did, []string{"env 2", "pull docker.io/library/missing:1", "keep-env 1", "keep-image aaaa"}) {
		t.Fatalf("%v, did %q", err, c.did)
	}
	// The same change, when the app listens: the value it did not give stays.
	delete(c.fail, "listens")
	got, err = s.SetContainer(context.Background(), id, other, "test operator")
	if err != nil || got.Revision != first+1 || got.Port != 80 || !slices.Equal(got.EnvNames, []string{"MORE", "SECRET_KEY"}) || f.serves(id) != name {
		t.Fatalf("%+v, %v", got, err)
	}
	if len(c.env) != 1 || c.env[envKey(id, 2)]["SECRET_KEY"] != secretValue {
		t.Fatalf("env %v", c.env)
	}
	// A variable the app never had needs a value, and an old revision is told.
	if _, err := s.SetContainer(context.Background(), id, ContainerInput{Image: appImage, Port: 80, Env: []ContainerEnv{{Name: "NEW"}}, ExpectedRevision: first + 1, Reason: "x"}, "test operator"); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	if _, err := s.SetContainer(context.Background(), id, other, "test operator"); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	if got, err := s.Container(context.Background(), id); err != nil || got.Image != other.Image || got.Status.State != "running" || got.Working != "" {
		t.Fatalf("%+v, %v", got, err)
	}
}

func TestContainerNewest(t *testing.T) {
	s, _, c, r := containerStore(t)
	first := setApp(t, s, r).Revision
	newest := func(revision uint64) Container {
		t.Helper()
		c.did = nil
		got, err := s.ChangeContainer(context.Background(), r.Account.ID, ContainerChange{Action: "newest", ExpectedRevision: revision, Reason: "x"}, "test operator")
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	if got := newest(first); got.Revision != first || !slices.Equal(c.did, []string{"pull " + appImage}) {
		t.Fatalf("the newest already: %+v, did %q", got, c.did)
	}
	c.images[appImage] = newImageID
	if got := newest(first); got.Revision != first+1 || got.ImageID != newImageID || c.env[envKey(r.Account.ID, 1)]["SECRET_KEY"] != secretValue {
		t.Fatalf("%+v, env %v", got, c.env)
	}
	// Its image went from the home: the same one is started again.
	delete(c.running, r.Account.UID)
	if got := newest(first + 1); got.Status.State != "running" {
		t.Fatalf("%+v", got)
	}
	// One that a person stopped stays stopped, with the same image and with a
	// newer one; the next start runs that.
	change := func(action string) Container {
		t.Helper()
		got, err := s.ChangeContainer(context.Background(), r.Account.ID, ContainerChange{Action: action, ExpectedRevision: s.apps[r.Account.ID].Revision, Reason: "x"}, "test operator")
		if err != nil {
			t.Fatal(action, err)
		}
		return got
	}
	change("stop")
	if got := newest(s.apps[r.Account.ID].Revision); got.Status.State != "stopped" || !slices.Equal(c.did, []string{"pull " + appImage}) {
		t.Fatalf("the newest already, stopped: %+v, did %q", got, c.did)
	}
	c.images[appImage] = appImageID
	if got := newest(s.apps[r.Account.ID].Revision); got.Status.State != "stopped" || got.ImageID != appImageID || c.running[r.Account.UID] || slices.Contains(c.did, "start true") {
		t.Fatalf("a newer one, stopped: %+v, did %q", got, c.did)
	}
	if got := change("start"); got.Status.State != "running" || c.units[r.Account.UID].ImageID != appImageID {
		t.Fatalf("%+v, units %+v", got, c.units)
	}
}

func TestContainerStopStartAndSuspend(t *testing.T) {
	s, f, c, r := containerStore(t)
	first := setApp(t, s, r).Revision
	ctx, id, uid := context.Background(), r.Account.ID, r.Account.UID
	change := func(action string, revision uint64) Container {
		t.Helper()
		got, err := s.ChangeContainer(ctx, id, ContainerChange{Action: action, ExpectedRevision: revision, Reason: "x"}, "test operator")
		if err != nil {
			t.Fatal(action, err)
		}
		return got
	}
	state := func(to string) {
		t.Helper()
		now := recordFor(t, s, id)
		if _, err := s.setState(ctx, id, StateInput{State: to, ExpectedRevision: now.Account.Revision, Reason: "x"}, "test operator"); err != nil {
			t.Fatal(to, err)
		}
	}
	state("suspended")
	if c.running[uid] {
		t.Fatal("a suspended account's app runs")
	}
	if got, err := s.Container(ctx, id); err != nil || got.Status.State != "suspended" {
		t.Fatalf("%+v, %v", got, err)
	}
	for _, action := range []string{"start", "newest"} {
		if _, err := s.ChangeContainer(ctx, id, ContainerChange{Action: action, ExpectedRevision: first, Reason: "x"}, "test operator"); !errors.Is(err, ErrConflict) || c.running[uid] {
			t.Fatalf("%s on a suspended account: %v", action, err)
		}
	}
	state("active")
	if !c.running[uid] {
		t.Fatal("the app did not come back with its account")
	}
	if got := change("stop", first); got.Status.State != "stopped" || c.running[uid] || f.serves(id) == "" {
		t.Fatalf("%+v", got)
	}
	state("suspended")
	state("active")
	if c.running[uid] {
		t.Fatal("a stopped app came back with its account")
	}
	c.fail["start"] = &ContainerError{Step: StepStart, Detail: "why"}
	_, err := s.ChangeContainer(ctx, id, ContainerChange{Action: "start", ExpectedRevision: first + 1, Reason: "x"}, "test operator")
	var failed *ContainerError
	if got, _ := s.Container(ctx, id); !errors.As(err, &failed) || got.Status.State != "stopped" || got.Working != "" || got.Revision != first+1 {
		t.Fatalf("%v, %+v", err, got)
	}
	delete(c.fail, "start")
	if got := change("start", first+1); got.Status.State != "running" || got.Revision != first+2 {
		t.Fatalf("%+v", got)
	}
	// An app that cannot be stopped keeps no account active: the suspension
	// stands, the answer says that something still runs, and the same again
	// tries it again.
	c.fail["stop"] = ErrUnavailable
	for range 2 {
		c.did = nil
		if _, err := suspend(s, recordFor(t, s, id)); !errors.Is(err, ErrUnavailable) || recordFor(t, s, id).Account.State != "suspended" || recordFor(t, s, id).Pending != nil || !slices.Contains(c.did, "stop") {
			t.Fatalf("%v, %+v, did %q", err, recordFor(t, s, id).Account, c.did)
		}
	}
	c.fail["stop"] = nil
	if _, err := suspend(s, recordFor(t, s, id)); err != nil || c.running[uid] {
		t.Fatal(err)
	}
}

func TestContainerFollowsPlanAndDelete(t *testing.T) {
	s, f, c, r := containerStore(t)
	setApp(t, s, r)
	ctx, id := context.Background(), r.Account.ID
	limits := DefaultLimits
	limits.MemoryMiB *= 2
	c.did = nil
	if _, err := s.setPlan(ctx, id, PlanInput{Plan: "big", Limits: limits, ExpectedRevision: r.Account.Revision, Reason: "x"}, "test operator"); err != nil {
		t.Fatal(err)
	}
	if c.level[r.Account.UID].MemoryMiB != limits.MemoryMiB || !slices.Equal(c.did, []string{"install aaaa"}) {
		t.Fatalf("limits %+v, did %q", c.level, c.did)
	}
	// A delete that removes nothing leaves the app running.
	now := recordFor(t, s, id)
	remove := DeleteInput{ExpectedRevision: now.Account.Revision, Reason: "x"}
	f.failure = "busy"
	if _, err := s.delete(ctx, id, remove, "test operator"); !errors.Is(err, ErrDeleteBusy) || !c.running[r.Account.UID] || f.serves(id) == "" {
		t.Fatalf("busy: %v, running %v", err, c.running)
	}
	// Nor does an app that cannot be stopped keep the account.
	f.failure = ""
	c.fail["stop"] = ErrUnavailable
	if _, err := s.delete(ctx, id, remove, "test operator"); err != nil {
		t.Fatal(err)
	}
	if len(c.records)+len(c.env)+len(c.units)+len(c.running)+len(s.apps) != 0 {
		t.Fatalf("the delete left %v %v %v %v", c.records, c.env, c.units, s.apps)
	}
}

func TestContainersOffKeepsThoseThereAre(t *testing.T) {
	s, _, c, r := containerStore(t)
	ctx, id := context.Background(), r.Account.ID
	c.off = true
	if _, err := s.SetContainer(ctx, id, appInput(0), "test operator"); !errors.Is(err, ErrContainersOff) || len(c.did) != 0 {
		t.Fatal(err, c.did)
	}
	if got, err := s.Container(ctx, id); err != nil || got.Offered || got.SetUp {
		t.Fatalf("%+v, %v", got, err)
	}
	c.off = false
	first := setApp(t, s, r).Revision
	c.off = true
	for i, action := range []string{"stop", "start", "remove"} {
		if _, err := s.ChangeContainer(ctx, id, ContainerChange{Action: action, ExpectedRevision: first + uint64(i), Reason: "x"}, "test operator"); err != nil {
			t.Fatal(action, err)
		}
	}
	bare := createFixtureNamed(t, s, "bareacct", "bare.test")
	c.off = false
	if _, err := s.SetContainer(ctx, bare.ID, appInput(0), "test operator"); !errors.Is(err, ErrConflict) {
		t.Fatalf("an account without a website: %v", err)
	}
	s.containers = nil
	if _, err := s.SetContainer(ctx, id, appInput(0), "test operator"); !errors.Is(err, ErrContainersOff) {
		t.Fatal(err)
	}
}

// restart is a new broker that finds what is on the disk.
func restart(t *testing.T, s *store, r record) {
	t.Helper()
	s.apps, s.installing = nil, nil
	if err := s.loadContainers(); err != nil {
		t.Fatal(err)
	}
	if err := s.finishContainersAtStart(context.Background()); err != nil {
		t.Fatal(err)
	}
	if c, has := s.apps[r.Account.ID]; has && c.Pending != nil {
		t.Fatalf("still pending: %+v", c.Pending)
	}
}

func TestContainerStartOfTheBrokerMakesTheServerMatchTheRecord(t *testing.T) {
	s, f, c, r := containerStore(t)
	ctx, id, uid := context.Background(), r.Account.ID, r.Account.UID
	// Stopped in the middle of a first setup.
	s.apps[id] = containerRecord{Version: 1, AccountID: id, UID: uid, Name: strings.Repeat("1", 32), Pending: &containerPending{Action: "set", Next: &containerSettings{Image: appImage}}, Events: []containerEvent{}}
	if err := c.Save(s.apps[id]); err != nil {
		t.Fatal(err)
	}
	c.env[envKey(id, 1)], c.units[uid], c.running[uid] = map[string]string{}, containerSettings{}, true
	c.did = nil
	restart(t, s, r)
	// Its download has ended before the folder it writes to is removed.
	if end, clear := slices.Index(c.did, "end-downloads"), slices.Index(c.did, "clear "+r.Account.Home); end < 0 || clear < end {
		t.Fatalf("the start did %q", c.did)
	}
	if len(c.records)+len(c.env)+len(c.units)+len(c.running)+len(s.apps) != 0 || f.serves(id) != "" {
		t.Fatalf("a first setup left %v %v %v", c.records, c.env, c.units)
	}
	setApp(t, s, r)
	good := s.apps[id]
	// Nothing was going on: an app that runs is not touched.
	c.did = nil
	restart(t, s, r)
	if !slices.Equal(c.did, []string{"end-downloads", "install aaaa", "sweep"}) || f.serves(id) != good.Name {
		t.Fatalf("a quiet start did %q", c.did)
	}
	// In the middle of a change, before and after the new app was accepted.
	next := containerSettings{Image: "docker.io/library/other:1", ImageID: newImageID, Port: 80, Env: 2}
	mid := good
	mid.Pending = &containerPending{Action: "set", Actor: "a", Reason: "x", Next: &next}
	_ = c.Save(mid)
	c.units[uid], c.env[envKey(id, 2)] = next, map[string]string{}
	restart(t, s, r)
	if got := s.apps[id]; got.Settings.ImageID != appImageID || c.units[uid].ImageID != appImageID || got.Revision != good.Revision || len(c.env) != 1 || got.Events[len(got.Events)-1].Status != "interrupted" {
		t.Fatalf("%+v, units %+v, env %v", got, c.units, c.env)
	}
	mid.Settings, mid.Pending = next, &containerPending{Action: "set", Actor: "a", Reason: "x", Settled: true}
	_ = c.Save(mid)
	c.env[envKey(id, 2)] = map[string]string{}
	restart(t, s, r)
	if got := s.apps[id]; got.Settings.ImageID != newImageID || c.units[uid].ImageID != newImageID || got.Revision != good.Revision+1 || got.Events[len(got.Events)-1].Status != "succeeded" || !c.running[uid] {
		t.Fatalf("%+v, units %+v", got, c.units)
	}
	// A stop that was begun is done; a stopped app stays stopped.
	mid = s.apps[id]
	mid.Stopped, mid.Pending = true, &containerPending{Action: "stop", Settled: true}
	_ = c.Save(mid)
	restart(t, s, r)
	if c.running[uid] {
		t.Fatal("the stop was forgotten")
	}
	// A removal that was begun is done.
	mid = s.apps[id]
	mid.Pending = &containerPending{Action: "remove"}
	_ = c.Save(mid)
	restart(t, s, r)
	if len(c.records)+len(c.env)+len(c.units)+len(s.apps) != 0 || f.serves(id) != "" {
		t.Fatalf("a removal left %v %v %v, serves %q", c.records, c.env, c.units, f.serves(id))
	}
	// The record of an account that is gone goes, and its units.
	setApp(t, s, r)
	gone := s.apps[id]
	gone.AccountID = strings.Repeat("f", 32)
	delete(c.records, id)
	_ = c.Save(gone)
	restart(t, s, r)
	if len(c.records)+len(c.units)+len(s.apps) != 0 {
		t.Fatalf("an account that is gone left %v %v", c.records, c.units)
	}
	_ = ctx
}

func TestContainerRoutes(t *testing.T) {
	s, _, c, r := containerStore(t)
	broker := brokerClient(t, s)
	ctx, id := context.Background(), r.Account.ID
	got, err := broker.SetContainer(ctx, id, appInput(0), "test operator")
	if err != nil || got.Image != appImage || got.Status.State != "running" {
		t.Fatalf("%+v, %v", got, err)
	}
	if got, err := broker.Container(ctx, id); err != nil || !got.SetUp || !got.Offered {
		t.Fatalf("%+v, %v", got, err)
	}
	if lines, err := broker.ContainerLog(ctx, id); err != nil || len(lines) != 1 || lines[0].Text != "a line" || !lines[0].At.Equal(s.apps[id].CreatedAt) {
		t.Fatalf("%+v, %v", lines, err)
	}
	c.fail["listens"] = &ContainerError{Step: StepPort, Detail: "listening on 8080", Ports: []int{8080}}
	in := appInput(got.Revision)
	in.Port = 81
	_, err = broker.SetContainer(ctx, id, in, "test operator")
	var failed *ContainerError
	if !errors.As(err, &failed) || failed.Step != StepPort || failed.Detail != "listening on 8080" || !slices.Equal(failed.Ports, []int{8080}) || strings.Contains(err.Error(), secretValue) {
		t.Fatalf("%v", err)
	}
	if got, err := broker.ChangeContainer(ctx, id, ContainerChange{Action: "stop", ExpectedRevision: in.ExpectedRevision, Reason: "x"}, "test operator"); err != nil || got.Status.State != "stopped" {
		t.Fatalf("%+v, %v", got, err)
	}
	c.off = true
	if _, err := broker.ChangeContainer(ctx, id, ContainerChange{Action: "newest", ExpectedRevision: in.ExpectedRevision + 1, Reason: "x"}, "test operator"); !errors.Is(err, ErrContainersOff) {
		t.Fatal(err)
	}
	if _, err := broker.ChangeContainer(ctx, id, ContainerChange{Action: "exec", ExpectedRevision: 2, Reason: "x"}, "test operator"); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	if _, err := broker.Container(ctx, strings.Repeat("e", 32)); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
}
