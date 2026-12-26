package hostaccounts

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// A copy key may add mail and remove itself, from this server alone, for 30
// days. What it may do is written out here a second time on purpose.
func TestCopyKeyIsForAddingMailAlone(t *testing.T) {
	ctx := context.Background()
	p, f := stalwartFixture(t)
	box := f.add(fakeMailObject{name: "info", kind: "User", domain: f.addDomain("fixture.test"), quota: 50 << 20, password: testMailPassword})
	box.appPasswords = []fakeAppPassword{{"p1", "app_ThePersonsOwnPhone01234567", map[string]any{"description": "my phone"}}, {"p2", "app_LeftByAnInterruptedTry0123", map[string]any{"description": copyKeyName}}}
	key, err := p.CreateCopyKey(ctx, "info@fixture.test", testMailPassword)
	if err != nil {
		t.Fatal(err)
	}
	// The one an interrupted try left is gone, the person's own is not.
	if len(box.appPasswords) != 2 || box.appPasswords[0].id != "p1" || box.appPasswords[1].id != key.ID || box.appPasswords[1].secret != key.Secret {
		t.Fatal(box.appPasswords, "for", key.ID)
	}
	made := box.appPasswords[1].made
	if got := slices.Sorted(maps.Keys(made)); !slices.Equal(got, []string{"allowedIps", "description", "expiresAt", "permissions"}) || made["description"] != "Sifruno mail copy" {
		t.Fatal(got, made["description"])
	}
	if ips := made["allowedIps"].(map[string]any); len(ips) != 1 || ips["127.0.0.1"] != true {
		t.Fatal(ips)
	}
	ends, err := time.Parse("2006-01-02T15:04:05Z", made["expiresAt"].(string))
	if left := time.Until(ends); err != nil || left > 30*24*time.Hour || left < 30*24*time.Hour-time.Minute || !key.Until.Equal(ends) {
		t.Fatal(made["expiresAt"], key.Until, err)
	}
	rights := made["permissions"].(map[string]any)
	may := rights["permissions"].(map[string]any)
	want := []string{"authenticate", "imapAppend", "imapAuthenticate", "imapCreate", "imapList", "imapStatus", "imapSubscribe",
		"sysAppPasswordDestroy", "sysSpamTrainingSampleDestroy", "sysSpamTrainingSampleGet", "sysSpamTrainingSampleQuery"}
	if rights["@type"] != "Replace" || len(rights) != 2 || !slices.Equal(slices.Sorted(maps.Keys(may)), want) {
		t.Fatal(rights)
	}
	for name, on := range may {
		if on != true {
			t.Error(name, on)
		}
	}
	if printed := fmt.Sprintf("%v %+v %#v %s %x %v", key, key, key, key, key, []copyKey{key}); strings.Contains(printed, key.Secret[4:]) || strings.Contains(printed, fmt.Sprintf("%x", key.Secret)) {
		t.Fatal("the key was printed: ", printed)
	}
}

func TestSignsInTakesOnlyAClearAnswer(t *testing.T) {
	ctx := context.Background()
	p, f := stalwartFixture(t)
	box := f.add(fakeMailObject{name: "info", kind: "User", domain: f.addDomain("fixture.test"), quota: 50 << 20, password: testMailPassword})
	check := func(label, address, password string, want bool, wantErr error) {
		t.Helper()
		if ok, err := p.SignsIn(ctx, address, password); ok != want || err != wantErr {
			t.Errorf("%s: %v %v", label, ok, err)
		}
	}
	check("the password", "info@fixture.test", testMailPassword, true, nil)
	check("another", "info@fixture.test", "Another-horse-78-staple", false, nil)
	check("no such mailbox", "sales@fixture.test", testMailPassword, false, nil)
	box.suspended = true
	check("the password of a suspended one", "info@fixture.test", testMailPassword, true, nil)
	check("another of a suspended one", "info@fixture.test", "Another-horse-78-staple", false, nil)
	box.suspended = false
	for _, status := range []int{204, 301, 400, 404, 429, 500, 503} {
		f.signIn = func(string, string) int { return status }
		check(fmt.Sprint("status ", status), "info@fixture.test", testMailPassword, false, ErrUnavailable)
	}
	f.signIn = nil
	f.down = true
	check("Stalwart down", "info@fixture.test", testMailPassword, false, ErrUnavailable)
	f.down = false
	os.Remove(filepath.Join(p.dir, "api.key"))
	check("a server without email", "info@fixture.test", testMailPassword, false, ErrEmailOff)
}

// Whatever step fails, no key comes back, and the error names nothing.
func TestCopyKeyOfAnOddAnswer(t *testing.T) {
	ctx := context.Background()
	made := func(id, secret any) map[string]any {
		return map[string]any{"created": map[string]any{"new": map[string]any{"id": id, "secret": secret}}}
	}
	good := "app_OnlyForTheseTests0123456789"
	for name, c := range map[string]struct {
		on, method string
		result     any
	}{
		"the list is refused":  {"get", "error", map[string]any{"type": "forbidden"}},
		"the old one stays":    {"destroy", "", map[string]any{"notDestroyed": map[string]any{"p2": map[string]any{"type": "forbidden"}}}},
		"the new one refused":  {"create", "", map[string]any{"notCreated": map[string]any{"new": map[string]any{"type": "overQuota", "description": good}}}},
		"no secret":            {"create", "", made("b", "")},
		"a secret with a line": {"create", "", made("b", good+"\nx")},
		"no id":                {"create", "", made("", good)},
		"an id with a slash":   {"create", "", made("../b", good)},
	} {
		p, f := stalwartFixture(t)
		box := f.add(fakeMailObject{name: "info", kind: "User", domain: f.addDomain("fixture.test"), quota: 50 << 20, password: testMailPassword})
		box.appPasswords = []fakeAppPassword{{"p2", "app_LeftByAnInterruptedTry0123", map[string]any{"description": copyKeyName}}}
		f.hook = func(method string, args map[string]any) (string, any, bool) {
			if _, set := args[c.on]; !set && method != "x:AppPassword/"+c.on {
				return "", nil, false
			}
			if c.method != "" {
				method = c.method
			}
			return method, c.result, true
		}
		if key, err := p.CreateCopyKey(ctx, "info@fixture.test", testMailPassword); err != ErrUnavailable || key != (copyKey{}) {
			t.Errorf("%s: %v %v", name, key.ID, err)
		}
	}
	p, f := stalwartFixture(t)
	f.add(fakeMailObject{name: "info", kind: "User", domain: f.addDomain("fixture.test"), quota: 50 << 20, password: testMailPassword})
	if _, err := p.CreateCopyKey(ctx, "info@fixture.test", "Another-horse-78-staple"); err != ErrUnavailable {
		t.Fatal(err)
	}
}

// A copy key is gone when the mail server refuses its secret, and at nothing
// less: not when it does not answer, not when it says that it removed the key
// and still takes it, and not while the mailbox is suspended, after which the
// key would open it again.
func TestRemoveCopyKey(t *testing.T) {
	ctx := context.Background()
	const address = "info@fixture.test"
	for _, one := range []struct {
		name   string
		change func(p *stalwartJMAP, f *fakeStalwart, box *fakeMailObject, key *copyKey)
		want   error
		left   int // copy keys the mailbox has afterwards
	}{
		{"as it was made", func(*stalwartJMAP, *fakeStalwart, *fakeMailObject, *copyKey) {}, nil, 0},
		{"removed already, or ended", func(_ *stalwartJMAP, _ *fakeStalwart, box *fakeMailObject, _ *copyKey) {
			box.appPasswords = box.appPasswords[:1]
		}, nil, 0},
		{"its mailbox is gone", func(_ *stalwartJMAP, f *fakeStalwart, _ *fakeMailObject, _ *copyKey) { f.accounts = nil }, nil, 1},
		{"its mailbox is suspended", func(_ *stalwartJMAP, _ *fakeStalwart, box *fakeMailObject, _ *copyKey) { box.suspended = true }, ErrUnavailable, 1},
		{"no answer", func(_ *stalwartJMAP, f *fakeStalwart, _ *fakeMailObject, _ *copyKey) { f.down = true }, ErrUnavailable, 1},
		{"it is removed and there is no answer after that", func(_ *stalwartJMAP, f *fakeStalwart, box *fakeMailObject, _ *copyKey) {
			f.signIn = func(string, string) int { return map[bool]int{true: 503}[len(box.appPasswords) == 1] }
		}, ErrUnavailable, 0},
		{"the server says so and does not do it", func(_ *stalwartJMAP, f *fakeStalwart, _ *fakeMailObject, key *copyKey) {
			f.hook = func(method string, _ map[string]any) (string, any, bool) {
				return method, map[string]any{"destroyed": []string{key.ID}}, method == "x:AppPassword/set"
			}
		}, ErrUnavailable, 1},
		{"it may not remove itself", func(_ *stalwartJMAP, f *fakeStalwart, _ *fakeMailObject, _ *copyKey) {
			f.hook = func(method string, _ map[string]any) (string, any, bool) {
				return "error", map[string]any{"type": "forbidden"}, method == "x:AppPassword/set"
			}
		}, ErrUnavailable, 1},
		{"another id", func(_ *stalwartJMAP, _ *fakeStalwart, _ *fakeMailObject, key *copyKey) { key.ID = "zz" }, ErrUnavailable, 1},
		{"a server without email", func(p *stalwartJMAP, _ *fakeStalwart, _ *fakeMailObject, _ *copyKey) {
			os.Remove(filepath.Join(p.dir, "api.key"))
		}, ErrEmailOff, 1},
	} {
		p, f := stalwartFixture(t)
		box := f.add(fakeMailObject{name: "info", kind: "User", domain: f.addDomain("fixture.test"), quota: 50 << 20, password: testMailPassword})
		box.appPasswords = []fakeAppPassword{{"p1", "app_ThePersonsOwnPhone01234567", map[string]any{"description": "my phone"}}}
		key, err := p.CreateCopyKey(ctx, address, testMailPassword)
		if err != nil {
			t.Fatal(err)
		}
		one.change(p, f, box, &key)
		if err := p.RemoveCopyKey(ctx, address, key); err != one.want {
			t.Errorf("%s: %v", one.name, err)
		}
		if box.appPasswords[0].id != "p1" || len(box.appPasswords)-1 != one.left {
			t.Errorf("%s: the mailbox has %d app passwords", one.name, len(box.appPasswords))
		}
	}
}

func TestCopyKeyFile(t *testing.T) {
	d := mailMoveDir{t.TempDir(), os.Geteuid()}
	first, second := idFor("a"), idFor("b")
	key := copyKey{ID: "b", Secret: "app_OnlyForTheseTests0123456789"}
	for _, at := range [][2]string{{first, "info"}, {first, "sales"}, {second, "info"}} {
		if err := d.SaveKey(at[0], at[1], key); err != nil {
			t.Fatal(err)
		}
	}
	file := filepath.Join(d.state, "mailmove", first, "info", "key")
	read := func() copyKey {
		t.Helper()
		var got copyKey
		raw, err := os.ReadFile(file)
		if err != nil || json.Unmarshal(raw, &got) != nil {
			t.Fatal(err)
		}
		return got
	}
	if read() != key {
		t.Fatal(read().ID)
	}
	for path := file; path != d.state; path = filepath.Dir(path) {
		info, err := os.Lstat(path)
		if want := map[bool]os.FileMode{true: 0o600, false: 0o700}[path == file]; err != nil || info.Mode().Perm() != want {
			t.Errorf("%s: %v %v", path, info.Mode(), err)
		}
	}
	key.ID = "c"
	if err := d.SaveKey(first, "info", key); err != nil || read() != key {
		t.Fatal(err)
	}
	if entries, _ := os.ReadDir(filepath.Dir(file)); len(entries) != 1 {
		t.Fatal(entries)
	}

	if err := d.Forget(first, "info"); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]bool{filepath.Join(first, "info"): false, filepath.Join(first, "sales"): true, filepath.Join(second, "info"): true} {
		if _, err := os.Stat(filepath.Join(d.state, "mailmove", path)); (err == nil) != want {
			t.Errorf("%s: %v", path, err)
		}
	}
	if d.Forget(first, "") != nil || d.Forget(first, "") != nil || d.Forget(first, "info") != nil {
		t.Fatal("removing what is not there failed")
	}
	if entries, _ := os.ReadDir(filepath.Join(d.state, "mailmove")); len(entries) != 1 || entries[0].Name() != second {
		t.Fatal(entries)
	}

	for _, bad := range [][2]string{{"", "info"}, {"..", "info"}, {first, "../" + second}, {first, ".."}, {first, "a/b"}} {
		if err := d.SaveKey(bad[0], bad[1], key); err != ErrInvalid {
			t.Errorf("saved at %q: %v", bad, err)
		}
		if err := d.Forget(bad[0], bad[1]); err != ErrInvalid {
			t.Errorf("forgot %q: %v", bad, err)
		}
	}
	if err := d.SaveKey(first, "", key); err != ErrInvalid {
		t.Fatal(err)
	}
}

// Nothing is written through a link or into a folder others can open.
func TestCopyKeyFolderMustBeTheBrokers(t *testing.T) {
	key, id := copyKey{ID: "b", Secret: "app_OnlyForTheseTests0123456789"}, idFor("a")
	for name, spoil := range map[string]func(state, elsewhere string){
		"the folder is a link": func(state, elsewhere string) { os.Symlink(elsewhere, filepath.Join(state, "mailmove")) },
		"the account's is a link": func(state, elsewhere string) {
			os.Mkdir(filepath.Join(state, "mailmove"), 0o700)
			os.Symlink(elsewhere, filepath.Join(state, "mailmove", id))
		},
		"others may open the folder": func(state, elsewhere string) {
			os.Mkdir(filepath.Join(state, "mailmove"), 0o700)
			os.Chmod(filepath.Join(state, "mailmove"), 0o755)
		},
		"the folder is a file":        func(state, elsewhere string) { os.WriteFile(filepath.Join(state, "mailmove"), nil, 0o600) },
		"the state folder is missing": func(state, elsewhere string) { os.Remove(state) },
	} {
		state, elsewhere := t.TempDir(), t.TempDir()
		spoil(state, elsewhere)
		if err := (mailMoveDir{state, os.Geteuid()}).SaveKey(id, "info", key); err != ErrUnavailable {
			t.Errorf("%s: %v", name, err)
		}
		if entries, _ := os.ReadDir(elsewhere); len(entries) != 0 {
			t.Errorf("%s: %v", name, entries)
		}
	}
	d := mailMoveDir{t.TempDir(), os.Geteuid() + 1}
	if err := d.SaveKey(id, "info", key); err != ErrUnavailable {
		t.Errorf("another owner: %v", err)
	}
	// A key a cut left half written is replaced.
	d.owner = os.Geteuid()
	at := filepath.Join(d.state, "mailmove", id, "info")
	os.MkdirAll(at, 0o700)
	os.WriteFile(filepath.Join(at, "key.sifruno-new"), []byte("half"), 0o600)
	if err := d.SaveKey(id, "info", key); err != nil {
		t.Fatal(err)
	}
	if raw, _ := os.ReadFile(filepath.Join(at, "key")); !bytes.Contains(raw, []byte(key.Secret)) {
		t.Fatal("not saved")
	}
}

func idFor(letter string) string { return strings.Repeat(letter, 32) }

// The samples of the mailbox itself, all pages of them, and in calls no
// larger than Stalwart takes. One that is gone already is no failure.
func TestTrainingSamples(t *testing.T) {
	ctx := context.Background()
	p, f := stalwartFixture(t)
	domain := f.addDomain("fixture.test")
	want := []string{}
	for n := range 2*maxDestroyed + 5 {
		want = append(want, fmt.Sprint("s", n))
	}
	box := f.add(fakeMailObject{name: "info", kind: "User", domain: domain, password: testMailPassword, samples: slices.Clone(want)})
	other := f.add(fakeMailObject{name: "sales", kind: "User", domain: domain, password: testMailPassword, samples: []string{"o1"}})
	key, err := p.CreateCopyKey(ctx, "info@fixture.test", testMailPassword)
	if err != nil {
		t.Fatal(err)
	}
	got, err := p.TrainingSamples(ctx, "info@fixture.test", key)
	if err != nil || !slices.Equal(got, want) {
		t.Fatal(len(got), err)
	}
	if err = p.ForgetTrainingSamples(ctx, "info@fixture.test", key, append(want[1:], "gone")); err != nil || !slices.Equal(box.samples, want[:1]) || len(other.samples) != 1 {
		t.Error(err, len(box.samples), other.samples)
	}
	if err = p.ForgetTrainingSamples(ctx, "info@fixture.test", key, nil); err != nil {
		t.Error(err)
	}
	for name, answer := range map[string]map[string]any{
		"the same page for ever": {"ids": []string{"a1"}},
		"no id":                  {"ids": []string{"../a"}},
		"not a list":             {"ids": 5},
		"one that stays":         {"notDestroyed": map[string]any{"s0": map[string]any{"type": "forbidden"}}},
		"no word of it":          {},
	} {
		f.hook = func(method string, args map[string]any) (string, any, bool) {
			return method, answer, (args["destroy"] != nil) == (answer["ids"] == nil)
		}
		_, listed := p.TrainingSamples(ctx, "info@fixture.test", key)
		if forgot := p.ForgetTrainingSamples(ctx, "info@fixture.test", key, []string{"s0"}); (listed == nil) == (forgot == nil) || listed != nil && listed != ErrUnavailable || forgot != nil && forgot != ErrUnavailable {
			t.Errorf("%s: %v %v", name, listed, forgot)
		}
		box.samples = slices.Clone(want[:1])
	}
	f.hook = nil
	box.appPasswords = nil
	_, listed := p.TrainingSamples(ctx, "info@fixture.test", key)
	if forgot := p.ForgetTrainingSamples(ctx, "info@fixture.test", key, want); listed != errKeyRefused || forgot != errKeyRefused {
		t.Error(listed, forgot)
	}
}
