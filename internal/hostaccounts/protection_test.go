package hostaccounts

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	bolt "go.etcd.io/bbolt"
	"golang.org/x/crypto/bcrypt"
	"sifruno/internal/htaccess"
	"sifruno/internal/olsweb"
)

const folderPassword = "correct horse 7"

// guardedFixture is a live site with a members folder and a page in it, on a
// server whose own address is 198.51.100.10.
func guardedFixture(t *testing.T) (*store, *fakeNative, record) {
	t.Helper()
	s, f := webStore(t)
	s.interfaces = func() ([]net.Addr, error) {
		own := &net.IPNet{IP: net.ParseIP("198.51.100.10"), Mask: net.CIDRMask(24, 32)}
		return []net.Addr{own, &net.IPNet{IP: net.ParseIP("2001:db8::10"), Mask: net.CIDRMask(64, 128)}}, nil
	}
	r := liveFixture(t, s)
	writeSiteFile(t, r, "members/index.html", "members")
	return s, f, r
}

// change makes one change at the record's revision now.
func change(t *testing.T, s *store, id string, in ProtectionInput) error {
	t.Helper()
	in.ExpectedRevision, in.Reason = recordFor(t, s, id).Account.Revision, "Protect a folder"
	_, err := s.changeProtection(context.Background(), id, in, "test operator")
	return err
}

func refusedWith(err error, code, at string) bool {
	var why *ProtectionError
	return errors.As(err, &why) && errors.Is(err, ErrProtectionRefused) && why.Code == code && why.At == at
}

var protectMembers = ProtectionInput{Change: ProtectFolder, Folder: "/members/", User: "anna", Password: folderPassword}

// passwordOf checks a password against what the web server reads.
func passwordOf(f *fakeNative, id, user, password string) bool {
	for _, data := range f.ownRealms[siteName(id)] {
		for line := range strings.Lines(string(data)) {
			name, hash, _ := strings.Cut(strings.TrimSuffix(line, "\n"), ":")
			if name == user {
				return bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) == nil
			}
		}
	}
	return false
}

// TestFolderProtectionFromFirstUserToLast walks acceptance criterion 1: a
// folder gets a password, a second user, another password and is opened
// again. After each step the config names exactly the one user file that is
// there, and the record, the journal and every answer hold no password.
func TestFolderProtectionFromFirstUserToLast(t *testing.T) {
	s, f, r := guardedFixture(t)
	id, site, ctx := r.Account.ID, siteName(r.Account.ID), context.Background()
	check := func(step string, users ...string) {
		t.Helper()
		after := recordFor(t, s, id)
		if after.Pending != nil || after.ProtectionNext != "" {
			t.Fatalf("%s: left pending %+v", step, after.Pending)
		}
		if want := 1 + min(len(users), 1); after.Version != want {
			t.Fatalf("%s: record of version %d, want %d", step, after.Version, want)
		}
		guarded := siteOf(t, f.sites, id).Protected
		files := slices.Collect(maps.Keys(f.ownRealms[site]))
		if len(users) == 0 {
			if guarded != nil || len(files) != 0 || after.Protection != "" || strings.Contains(vhostOf(t, f, id), "realm") {
				t.Fatalf("%s: config %+v files %v record %q", step, guarded, files, after.Protection)
			}
			return
		}
		if len(guarded) != 1 || guarded[0].Path != "/members/" || !slices.Equal(files, []string{guarded[0].UserFile}) || !strings.Contains(vhostOf(t, f, id), guarded[0].UserFile) {
			t.Fatalf("%s: config %+v files %v", step, guarded, files)
		}
		view, err := s.protection(ctx, id)
		if err != nil || view.Revision != after.Account.Revision || !reflect.DeepEqual(view.Folders, []ProtectedFolder{{Path: "/members/", Users: users}}) {
			t.Fatalf("%s: view %+v %v", step, view, err)
		}
		answer, _ := json.Marshal(view)
		if bytes.Contains(answer, []byte("$2")) {
			t.Fatalf("%s: the answer holds a hash: %s", step, answer)
		}
	}
	first := recordFor(t, s, id).Account.Revision
	if err := change(t, s, id, protectMembers); err != nil {
		t.Fatal(err)
	}
	check("protect", "anna")
	if !passwordOf(f, id, "anna", folderPassword) || passwordOf(f, id, "anna", "Correct horse 7") {
		t.Fatal("the user file does not hold the password")
	}
	if err := change(t, s, id, ProtectionInput{Change: AddFolderUser, Folder: "/members/", User: "Anna", Password: "another one 8"}); err != nil {
		t.Fatal(err)
	}
	check("add", "Anna", "anna")
	if err := change(t, s, id, ProtectionInput{Change: SetFolderPassword, Folder: "/members/", User: "anna", Password: "changed it 99"}); err != nil {
		t.Fatal(err)
	}
	check("password", "Anna", "anna")
	if !passwordOf(f, id, "anna", "changed it 99") || passwordOf(f, id, "anna", folderPassword) || !passwordOf(f, id, "Anna", "another one 8") {
		t.Fatal("the change touched the wrong password")
	}
	if err := change(t, s, id, ProtectionInput{Change: RemoveFolderUser, Folder: "/members/", User: "anna"}); err != nil {
		t.Fatal(err)
	}
	check("remove", "Anna")
	if err := change(t, s, id, ProtectionInput{Change: RemoveFolderUser, Folder: "/members/", User: "Anna"}); !refusedWith(err, RefusedLastUser, "Anna") {
		t.Fatalf("the last user: %v", err)
	}
	if err := change(t, s, id, ProtectionInput{Change: UnprotectFolder, Folder: "/members/"}); err != nil {
		t.Fatal(err)
	}
	check("unprotect")
	after := recordFor(t, s, id)
	if after.Account.Revision != first+5 {
		t.Fatalf("revision %d after %d", after.Account.Revision, first)
	}
	actions := historyActions(t, s, id)
	if want := slices.Repeat([]string{"protection:intended", "protection:succeeded"}, 5); !slices.Equal(actions[len(actions)-10:], want) {
		t.Fatalf("journal %v", actions)
	}
	rows, _ := json.Marshal(historyOf(t, s, id))
	stored, _ := json.Marshal(after)
	for _, secret := range []string{folderPassword, "another one 8", "changed it 99", "$2b$"} {
		if bytes.Contains(rows, []byte(secret)) || bytes.Contains(stored, []byte(secret)) {
			t.Fatalf("%q is in the journal or the record", secret)
		}
	}
}

func TestBlockedAddressesGoLive(t *testing.T) {
	s, f, r := guardedFixture(t)
	id := r.Account.ID
	for _, in := range []ProtectionInput{
		{Change: BlockAddress, Address: "203.0.113.7/32", Note: "Spam in the form"},
		{Change: BlockAddress, Address: "20.0.0.0/8"},
		{Change: BlockAddress, Address: "9.9.9.0/24"},
	} {
		if err := change(t, s, id, in); err != nil {
			t.Fatal(err)
		}
	}
	if got := siteOf(t, f.sites, id).Blocked; !slices.Equal(got, []string{"20.0.0.0/8", "203.0.113.7/32", "9.9.9.0/24"}) {
		t.Fatalf("site %v", got)
	}
	view, err := s.protection(context.Background(), id)
	want := []BlockedNetwork{{Address: "9.9.9.0/24"}, {Address: "20.0.0.0/8"}, {Address: "203.0.113.7/32", Note: "Spam in the form"}}
	if err != nil || !reflect.DeepEqual(view.Blocked, want) || view.BlockedLeft != olsweb.MaxBlockedNetworks-3 {
		t.Fatalf("view %+v %v", view, err)
	}
	for in, covering := range map[string]string{"203.0.113.7/32": "203.0.113.7/32", "20.1.2.3/32": "20.0.0.0/8", "9.9.9.128/25": "9.9.9.0/24"} {
		if err := change(t, s, id, ProtectionInput{Change: BlockAddress, Address: in}); !refusedWith(err, RefusedBlocked, covering) {
			t.Errorf("%s again: %v", in, err)
		}
	}
	// A larger network than a blocked one is a new rule.
	if err := change(t, s, id, ProtectionInput{Change: BlockAddress, Address: "9.9.0.0/16"}); err != nil {
		t.Fatal(err)
	}
	for _, address := range []string{"9.9.0.0/16", "9.9.9.0/24", "20.0.0.0/8", "203.0.113.7/32"} {
		if err := change(t, s, id, ProtectionInput{Change: UnblockAddress, Address: address}); err != nil {
			t.Fatal(err)
		}
	}
	if err := change(t, s, id, ProtectionInput{Change: UnblockAddress, Address: "9.9.9.0/24"}); !refusedWith(err, RefusedNotBlocked, "9.9.9.0/24") {
		t.Fatalf("unblocked twice: %v", err)
	}
	if after := recordFor(t, s, id); after.Protection != "" || siteOf(t, f.sites, id).Blocked != nil {
		t.Fatalf("left %q", after.Protection)
	}
}

// TestServersOwnAddressIsNotBlocked: a website refuses no address of the
// server it is on.
func TestServersOwnAddressIsNotBlocked(t *testing.T) {
	s, _, r := guardedFixture(t)
	id := r.Account.ID
	before := historyActions(t, s, id)
	for address, own := range map[string]string{"198.51.100.10/32": "198.51.100.10", "198.51.100.0/24": "198.51.100.10", "198.0.0.0/8": "198.51.100.10", "127.0.0.1/32": "127.0.0.1", "127.5.0.0/16": "127.0.0.1", "127.0.0.0/8": "127.0.0.1"} {
		if err := change(t, s, id, ProtectionInput{Change: BlockAddress, Address: address}); !refusedWith(err, RefusedServerAddress, own) {
			t.Errorf("%s: %v", address, err)
		}
	}
	if after := historyActions(t, s, id); !slices.Equal(after, before) {
		t.Fatalf("a refusal was journaled: %v", after)
	}
	s.interfaces = func() ([]net.Addr, error) { return nil, errors.New("netlink") }
	if err := change(t, s, id, ProtectionInput{Change: BlockAddress, Address: "203.0.113.7/32"}); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("addresses unknown: %v", err)
	}
	s.interfaces = nil
	if err := change(t, s, id, ProtectionInput{Change: BlockAddress, Address: "203.0.113.7/32"}); err != nil {
		t.Fatalf("this computer's own addresses: %v", err)
	}
}

// TestProtectedFolderPath is the table of what a person may write for a
// folder: one path comes out, or the reason why none does.
func TestProtectedFolderPath(t *testing.T) {
	for typed, want := range map[string]string{
		"members": "/members/", "/members": "/members/", "members/": "/members/", "/members/": "/members/", " members ": "/members/",
		"Members": "/Members/", "shop/private": "/shop/private/", "wp-admin": "/wp-admin/", "a.b_c@d~e-f": "/a.b_c@d~e-f/",
	} {
		if got, problem := ProtectedFolderPath(typed); got != want || problem != "" {
			t.Errorf("%q: %q %q", typed, got, problem)
		}
	}
	for typed, word := range map[string]string{
		"": "folder's name", "  ": "folder's name", "/": "whole website", "///": "whole website",
		"..": "..", "../etc": "..", "members/../x": "..", "./members": ".", "members/.": ".", "/..": "..",
		"members//x": "one /", "//members": "one /", "members%20x": "%", "%2e%2e": "%", "%6dembers": "%",
		".well-known": "dot", "members/.git": "dot", ".well-known/acme-challenge": "dot",
		`members\x`: "between", "https://example.com/members": "address", "my files": "letters", "mitglieder-ü": "letters",
		"a\nb": "letters", "a\x00b": "letters", "a?b": "letters", "a#b": "letters", `a"b`: "letters", "a{b}": "letters", "a*": "letters", "a+b": "letters",
		strings.Repeat("a", 300): "200",
	} {
		if got, problem := ProtectedFolderPath(typed); got != "" || !strings.Contains(problem, word) {
			t.Errorf("%q: %q %q, want a reason with %q", typed, got, problem, word)
		}
	}
}

func TestBlockedNetworkOf(t *testing.T) {
	for typed, want := range map[string]string{
		"203.0.113.7": "203.0.113.7/32", " 203.0.113.7 ": "203.0.113.7/32", "203.0.113.7/32": "203.0.113.7/32", "203.0.113.0/24": "203.0.113.0/24", "20.0.0.0/8": "20.0.0.0/8",
	} {
		if got, problem := BlockedNetworkOf(typed); got != want || problem != "" {
			t.Errorf("%q: %q %q", typed, got, problem)
		}
	}
	for typed, word := range map[string]string{
		"": "203.0.113.7", "example.com": "203.0.113.7", "1.2.3": "203.0.113.7", "1.2.3.256": "203.0.113.7", "01.2.3.4": "203.0.113.7", "1.2.3.4/33": "203.0.113.7", "1.2.3.4/": "203.0.113.7",
		"1.2.3.*": "203.0.113.7", "1.2.3.4-1.2.3.9": "203.0.113.7", "1.2.3.4 1.2.3.5": "203.0.113.7", "1.2.3.4/08": "203.0.113.7",
		"2001:db8::1": "only IPv4 addresses can be blocked here", "2001:db8::/32": "at Cloudflare", "::ffff:1.2.3.4": "IPv6", "::/0": "IPv6", "fe80::1%eth0": "IPv6",
		"0.0.0.0/0": "every address", "1.2.3.4/0": "every address", "8.0.0.0/7": "too large", "203.0.113.7/24": "203.0.113.0/24",
	} {
		if got, problem := BlockedNetworkOf(typed); got != "" || !strings.Contains(problem, word) {
			t.Errorf("%q: %q %q, want a reason with %q", typed, got, problem, word)
		}
	}
}

// TestProtectionInputFields: a change takes its own fields and no other, in
// their final form, and no problem repeats a password.
func TestProtectionInputFields(t *testing.T) {
	good := []ProtectionInput{
		protectMembers,
		{Change: AddFolderUser, Folder: "/members/", User: "ben@example.com", Password: strings.Repeat("~", MaxFolderPassword)},
		{Change: SetFolderPassword, Folder: "/members/", User: "anna", Password: "12345678"},
		{Change: RemoveFolderUser, Folder: "/members/", User: "anna"},
		{Change: UnprotectFolder, Folder: "/members/"},
		{Change: BlockAddress, Address: "203.0.113.7/32", Note: strings.Repeat("é", MaxBlockedNote/2)},
		{Change: UnblockAddress, Address: "203.0.113.7/32"},
	}
	for _, in := range good {
		if got := CheckProtectionInput(in); len(got) != 0 {
			t.Errorf("%s: %+v", in.Change, got)
		}
	}
	for name, tc := range map[string]struct {
		field string
		base  int
		edit  func(*ProtectionInput)
	}{
		"no change":              {"change", 0, func(in *ProtectionInput) { in.Change = "" }},
		"unknown change":         {"change", 0, func(in *ProtectionInput) { in.Change = "Protect_folder" }},
		"path not in final form": {"folder", 0, func(in *ProtectionInput) { in.Folder = "members" }},
		"path up":                {"folder", 0, func(in *ProtectionInput) { in.Folder = "/../" }},
		"no folder":              {"folder", 4, func(in *ProtectionInput) { in.Folder = "" }},
		"no user":                {"user", 0, func(in *ProtectionInput) { in.User = "" }},
		"user with a colon":      {"user", 0, func(in *ProtectionInput) { in.User = "an:na" }},
		"user with a line":       {"user", 0, func(in *ProtectionInput) { in.User = "anna\nroot" }},
		"long user":              {"user", 0, func(in *ProtectionInput) { in.User = strings.Repeat("a", 65) }},
		"no password":            {"password", 1, func(in *ProtectionInput) { in.Password = "" }},
		"short password":         {"password", 1, func(in *ProtectionInput) { in.Password = "secret7" }},
		"long password":          {"password", 1, func(in *ProtectionInput) { in.Password = strings.Repeat("s", 73) }},
		"password with a space":  {"password", 1, func(in *ProtectionInput) { in.Password = "secret 77 " }},
		"password not ASCII":     {"password", 1, func(in *ProtectionInput) { in.Password = "secrét 777" }},
		"password with a line":   {"password", 1, func(in *ProtectionInput) { in.Password = "secret\n777" }},
		"address in short form":  {"address", 5, func(in *ProtectionInput) { in.Address = "203.0.113.7" }},
		"all addresses":          {"address", 5, func(in *ProtectionInput) { in.Address = "0.0.0.0/0" }},
		"long note":              {"note", 5, func(in *ProtectionInput) { in.Note = strings.Repeat("n", MaxBlockedNote+1) }},
		"note with a line":       {"note", 5, func(in *ProtectionInput) { in.Note = "a\nb" }},
		"a password too many":    {"password", 3, func(in *ProtectionInput) { in.Password = "secret 777" }},
		"a user too many":        {"user", 4, func(in *ProtectionInput) { in.User = "anna" }},
		"an address too many":    {"address", 0, func(in *ProtectionInput) { in.Address = "203.0.113.7/32" }},
		"a folder too many":      {"folder", 5, func(in *ProtectionInput) { in.Folder = "/members/" }},
		"a note too many":        {"note", 6, func(in *ProtectionInput) { in.Note = "x" }},
	} {
		in := good[tc.base]
		tc.edit(&in)
		got := CheckProtectionInput(in)
		if len(got) != 1 || got[0].Field != tc.field || got[0].Message == "" {
			t.Errorf("%s: %+v", name, got)
		}
		for _, p := range got {
			if in.Password != "" && strings.Contains(p.Message, in.Password) {
				t.Errorf("%s: the password is in %q", name, p.Message)
			}
		}
	}
}

// TestWhatTheFolderIs: only a folder of the website's own, reached through no
// link, can be protected, and the answer says what is there instead.
func TestWhatTheFolderIs(t *testing.T) {
	s, f, r := guardedFixture(t)
	id, root := r.Account.ID, r.Account.PublicHTML
	writeSiteFile(t, r, "plain", "a file")
	outside := t.TempDir()
	for name, target := range map[string]string{"link": "members", "away": outside} {
		if err := os.Symlink(target, filepath.Join(root, name)); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Join(root, "members", "inner"), 0o755); err != nil {
		t.Fatal(err)
	}
	for path, code := range map[string]string{
		"/shop/": RefusedNoFolder, "/Members/": RefusedNoFolder, "/members/none/": RefusedNoFolder,
		"/link/": RefusedFolderLink, "/link/inner/": RefusedFolderLink, "/away/": RefusedFolderLink, "/plain/": RefusedNotFolder,
	} {
		in := protectMembers
		in.Folder = path
		if err := change(t, s, id, in); !refusedWith(err, code, path) {
			t.Errorf("%s: %v, want %s", path, err, code)
		}
	}
	if len(f.ownRealms) != 0 || recordFor(t, s, id).Protection != "" {
		t.Fatal("a refused folder left something")
	}
	in := protectMembers
	in.Folder = "/members/inner/"
	if err := change(t, s, id, in); err != nil {
		t.Fatal(err)
	}
}

func TestProtectionRefusals(t *testing.T) {
	s, _, r := guardedFixture(t)
	id := r.Account.ID
	for _, path := range []string{"members/inner/x", "other/y"} {
		writeSiteFile(t, r, path, "x")
	}
	inner := protectMembers
	inner.Folder = "/members/inner/"
	if err := change(t, s, id, inner); err != nil {
		t.Fatal(err)
	}
	if err := change(t, s, id, protectMembers); !refusedWith(err, RefusedAround, "/members/inner/") {
		t.Fatalf("around: %v", err)
	}
	if err := change(t, s, id, ProtectionInput{Change: UnprotectFolder, Folder: "/members/inner/"}); err != nil {
		t.Fatal(err)
	}
	if err := change(t, s, id, protectMembers); err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		in       ProtectionInput
		code, at string
	}{
		"twice":              {protectMembers, RefusedProtected, "/members/"},
		"inside":             {inner, RefusedInside, "/members/"},
		"a user again":       {ProtectionInput{Change: AddFolderUser, Folder: "/members/", User: "anna", Password: folderPassword}, RefusedUserTaken, "anna"},
		"no such user":       {ProtectionInput{Change: SetFolderPassword, Folder: "/members/", User: "ben", Password: folderPassword}, RefusedNoUser, "ben"},
		"remove no one":      {ProtectionInput{Change: RemoveFolderUser, Folder: "/members/", User: "ben"}, RefusedNoUser, "ben"},
		"another folder":     {ProtectionInput{Change: AddFolderUser, Folder: "/other/", User: "ben", Password: folderPassword}, RefusedNotProtected, "/other/"},
		"open an open one":   {ProtectionInput{Change: UnprotectFolder, Folder: "/other/"}, RefusedNotProtected, "/other/"},
		"unblock an unknown": {ProtectionInput{Change: UnblockAddress, Address: "203.0.113.7/32"}, RefusedNotBlocked, "203.0.113.7/32"},
	} {
		if err := change(t, s, id, tc.in); !refusedWith(err, tc.code, tc.at) {
			t.Errorf("%s: %v", name, err)
		}
	}
	ctx := context.Background()
	stale := ProtectionInput{Change: UnprotectFolder, Folder: "/members/", ExpectedRevision: recordFor(t, s, id).Account.Revision - 1, Reason: "x"}
	if _, err := s.changeProtection(ctx, id, stale, "test operator"); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale: %v", err)
	}
	now := stale
	now.ExpectedRevision++
	done := busy(s, id)
	if _, err := s.changeProtection(ctx, id, now, "test operator"); !errors.Is(err, ErrConflict) {
		t.Fatalf("during an install: %v", err)
	}
	done()
	if _, err := s.changeProtection(ctx, strings.Repeat("b", 32), now, "test operator"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("another id: %v", err)
	}
	if _, err := s.protection(ctx, strings.Repeat("b", 32)); !errors.Is(err, ErrNotFound) {
		t.Fatalf("read of another id: %v", err)
	}
	// Suspended, the set waits in the record and comes back with the site.
	kept := recordFor(t, s, id)
	if _, err := suspend(s, kept); err != nil {
		t.Fatal(err)
	}
	now.ExpectedRevision = recordFor(t, s, id).Account.Revision
	if _, err := s.changeProtection(ctx, id, now, "test operator"); !errors.Is(err, ErrConflict) {
		t.Fatalf("suspended: %v", err)
	}
	if got := recordFor(t, s, id); got.Protection != kept.Protection {
		t.Fatalf("suspended record %q", got.Protection)
	}
}

// TestProtectionBesideConvertedRules: the rules a move converted stay as they
// are, are shown for reading, and share one bound with a person's own.
func TestProtectionBesideConvertedRules(t *testing.T) {
	s, f := webStore(t)
	r := liveFixture(t, s)
	id, site, ctx := r.Account.ID, siteName(r.Account.ID), context.Background()
	for _, path := range []string{"members/a", "wp-content/plugins/akismet/views/a", "private/a"} {
		writeSiteFile(t, r, path, "x")
	}
	done := busy(s, id)
	if err := s.setSiteFolders(ctx, id, fixtureProtection(id), "test operator", "Move a website here"); err != nil {
		t.Fatal(err)
	}
	done()
	moved, realms := recordFor(t, s, id).Folders, maps.Clone(f.realms[site])
	writeSiteFile(t, r, shopPlugin, "Require all denied\n")
	if err := s.reloadForHtaccess(ctx); err != nil {
		t.Fatal(err)
	}
	closed := protectMembers
	closed.Folder = "/wp-content/plugins/akismet/views/"
	if err := change(t, s, id, closed); !refusedWith(err, RefusedClosed, "/wp-content/plugins/akismet/") {
		t.Fatalf("in a closed folder: %v", err)
	}
	// Its own password may replace a converted one, and adds to the others.
	for _, folder := range []string{"/private/", "/members/"} {
		in := protectMembers
		in.Folder = folder
		if err := change(t, s, id, in); err != nil {
			t.Fatalf("%s: %v", folder, err)
		}
	}
	after := recordFor(t, s, id)
	if after.Folders != moved || !reflect.DeepEqual(f.realms[site], realms) || len(f.ownRealms[site]) != 2 {
		t.Fatalf("the converted rules changed: %q, files %v and %v", after.Folders, f.realms[site], f.ownRealms[site])
	}
	got := siteOf(t, f.sites, id)
	if !slices.Equal(folderPaths(got.Folders), []string{"/members/", "/wp-content/plugins/akismet/", shopFolder}) || len(got.Protected) != 2 {
		t.Fatalf("site %+v %+v", got.Folders, got.Protected)
	}
	view, err := s.protection(ctx, id)
	if err != nil || len(view.FileRules) != 3 || view.FoldersLeft != olsweb.MaxFoldersPerSite-5 || view.UsersLeft != MaxProtectedUsers-2 {
		t.Fatalf("view %+v %v", view, err)
	}
	if rule := view.FileRules[0]; rule.Source != "move" || rule.File != "" || !strings.Contains(rule.Rule, "counts instead") {
		t.Fatalf("moved %+v", rule)
	}
	if rule := view.FileRules[2]; rule.Path != shopFolder || rule.Source != "htaccess" || rule.File != "public_html/"+shopPlugin {
		t.Fatalf("live %+v", rule)
	}
	// Removing what the page set leaves the converted rules in force.
	for _, folder := range []string{"/private/", "/members/"} {
		if err := change(t, s, id, ProtectionInput{Change: UnprotectFolder, Folder: folder}); err != nil {
			t.Fatal(err)
		}
	}
	if got := siteOf(t, f.sites, id); len(got.Folders) != 3 || got.Protected != nil || !reflect.DeepEqual(f.realms[site], realms) {
		t.Fatalf("after: %+v", got)
	}
}

// TestProtectionIsBounded: converted and own folders share MaxFoldersPerSite,
// whichever comes first, and users and addresses have their own bound.
func TestProtectionIsBounded(t *testing.T) {
	rules := make([]olsweb.Folder, olsweb.MaxFoldersPerSite-1)
	for i := range rules {
		rules[i] = olsweb.Folder{Path: fmt.Sprintf("/c%02d/", i), Hosts: olsweb.HostsNone}
	}
	var p siteProtection
	p, err := p.changed(protectMembers, "h", rules)
	if err != nil {
		t.Fatal(err)
	}
	more := protectMembers
	more.Folder = "/more/"
	if _, err := p.changed(more, "h", rules); !refusedWith(err, RefusedFoldersFull, "") {
		t.Fatalf("folders: %v", err)
	}
	for i := p.users(); i < MaxProtectedUsers; i++ {
		if p, err = p.changed(ProtectionInput{Change: AddFolderUser, Folder: "/members/", User: fmt.Sprintf("u%02d", i)}, "h", nil); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := p.changed(ProtectionInput{Change: AddFolderUser, Folder: "/members/", User: "zoe"}, "h", nil); !refusedWith(err, RefusedUsersFull, "") {
		t.Fatalf("users: %v", err)
	}
	if _, err := p.changed(more, "h", nil); !refusedWith(err, RefusedUsersFull, "") {
		t.Fatalf("users of a new folder: %v", err)
	}
	for i := range olsweb.MaxBlockedNetworks {
		if p, err = p.changed(ProtectionInput{Change: BlockAddress, Address: fmt.Sprintf("20.0.%d.0/24", i)}, "", nil); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := p.changed(ProtectionInput{Change: BlockAddress, Address: "9.9.9.9/32"}, "", nil); !refusedWith(err, RefusedBlockedFull, "") {
		t.Fatalf("addresses: %v", err)
	}

	// Rules the website's files get later find the room that is left: the
	// page's folder stays, and the config stays whole.
	s, f, r := guardedFixture(t)
	if err := change(t, s, r.Account.ID, protectMembers); err != nil {
		t.Fatal(err)
	}
	for i := range olsweb.MaxFoldersPerSite {
		writeSiteFile(t, r, fmt.Sprintf("p%02d/.htaccess", i), "Require all denied\n")
	}
	if err := s.reloadForHtaccess(context.Background()); err != nil {
		t.Fatal(err)
	}
	got := siteOf(t, f.sites, r.Account.ID)
	if len(got.Folders) != olsweb.MaxFoldersPerSite-1 || len(got.Protected) != 1 {
		t.Fatalf("%d folders beside %d", len(got.Folders), len(got.Protected))
	}
	rulesNow, err := s.siteAccessRules(context.Background(), r.Account.ID)
	if err != nil || len(rulesNow.NotApplied) != 1 {
		t.Fatalf("the rule with no room is not reported: %+v %v", rulesNow.NotApplied, err)
	}
	if err := change(t, s, r.Account.ID, ProtectionInput{Change: UnprotectFolder, Folder: "/members/"}); err != nil {
		t.Fatal(err)
	}
	if got := siteOf(t, f.sites, r.Account.ID); len(got.Folders) != olsweb.MaxFoldersPerSite {
		t.Fatalf("the room that came free is not used: %d", len(got.Folders))
	}
	if err := change(t, s, r.Account.ID, protectMembers); !refusedWith(err, RefusedFoldersFull, "") {
		t.Fatalf("no room: %v", err)
	}
}

// TestMoveKeepsThePagesProtection: a move writes its rules beside the page's,
// never over their files, also when its config is refused.
func TestMoveKeepsThePagesProtection(t *testing.T) {
	s, f, r := guardedFixture(t)
	id, site, ctx := r.Account.ID, siteName(r.Account.ID), context.Background()
	if err := change(t, s, id, protectMembers); err != nil {
		t.Fatal(err)
	}
	defer busy(s, id)()
	f.failure = "sites-reject"
	if err := s.setSiteFolders(ctx, id, fixtureProtection(id), "test operator", "Move a website here"); !errors.Is(err, ErrWebRejected) {
		t.Fatalf("rejected move: %v", err)
	}
	if len(f.ownRealms[site]) != 1 {
		t.Fatal("a rejected move removed the page's password file")
	}
	f.failure = ""
	if err := s.setSiteFolders(ctx, id, fixtureProtection(id), "test operator", "Move a website here"); err != nil {
		t.Fatal(err)
	}
	if got := siteOf(t, f.sites, id); len(got.Protected) != 1 || len(got.Folders) != 2 || len(f.ownRealms[site]) != 1 {
		t.Fatalf("after the move: %+v %+v", got.Protected, got.Folders)
	}
	// Rules that do not fit beside the page's are refused before the journal.
	before := historyActions(t, s, id)
	full := SiteProtection{Users: map[string][]byte{}}
	for i := range olsweb.MaxFoldersPerSite {
		full.Folders = append(full.Folders, olsweb.Folder{Path: fmt.Sprintf("/c%02d/", i), Hosts: olsweb.HostsNone})
	}
	if err := s.setSiteFolders(ctx, id, full, "test operator", "Move a website here"); !errors.Is(err, ErrConflict) {
		t.Fatalf("too many: %v", err)
	}
	if after := historyActions(t, s, id); !slices.Equal(after, before) {
		t.Fatalf("journal %v", after)
	}
}

// TestProtectionInAContainer: an app in a container answers for every path
// without the website's folders, so a folder cannot be protected there; an
// address can be blocked, and what was set before can be taken away.
func TestProtectionInAContainer(t *testing.T) {
	s, f, _, r := containerStore(t)
	id := r.Account.ID
	writeSiteFile(t, r, "members/x", "x")
	if err := change(t, s, id, protectMembers); err != nil {
		t.Fatal(err)
	}
	setApp(t, s, r)
	view, err := s.protection(context.Background(), id)
	if err != nil || !view.Container {
		t.Fatalf("view %+v %v", view, err)
	}
	writeSiteFile(t, r, "other/x", "x")
	other := protectMembers
	other.Folder = "/other/"
	if err := change(t, s, id, other); !refusedWith(err, RefusedContainer, "") {
		t.Fatalf("protect: %v", err)
	}
	if err := change(t, s, id, ProtectionInput{Change: BlockAddress, Address: "203.0.113.7/32"}); err != nil {
		t.Fatalf("block: %v", err)
	}
	if err := change(t, s, id, ProtectionInput{Change: UnprotectFolder, Folder: "/members/"}); err != nil {
		t.Fatalf("unprotect: %v", err)
	}
	if got := siteOf(t, f.sites, id); got.Protected != nil || len(got.Blocked) != 1 {
		t.Fatalf("site %+v %v", got.Protected, got.Blocked)
	}
}

// TestRejectedProtectionKeepsTheOldState: acceptance criterion 2, a config
// that fails its test.
func TestRejectedProtectionKeepsTheOldState(t *testing.T) {
	s, f, r := guardedFixture(t)
	id, site := r.Account.ID, siteName(r.Account.ID)
	if err := change(t, s, id, protectMembers); err != nil {
		t.Fatal(err)
	}
	before, files := recordFor(t, s, id), maps.Clone(f.ownRealms[site])
	f.failure = "sites-reject"
	if err := change(t, s, id, ProtectionInput{Change: SetFolderPassword, Folder: "/members/", User: "anna", Password: "changed it 99"}); !errors.Is(err, ErrWebRejected) {
		t.Fatalf("rejected: %v", err)
	}
	after := recordFor(t, s, id)
	if after.Pending != nil || after.Protection != before.Protection || after.ProtectionNext != "" || after.Account != before.Account || !reflect.DeepEqual(f.ownRealms[site], files) {
		t.Fatalf("a rejected change left %+v, files %v", after, f.ownRealms[site])
	}
	if h := historyActions(t, s, id); h[len(h)-1] != "protection:rejected" {
		t.Fatalf("journal %v", h)
	}
	// A user file that cannot be written ends it before the journal.
	f.failure = "realms-write"
	if err := change(t, s, id, ProtectionInput{Change: SetFolderPassword, Folder: "/members/", User: "anna", Password: "changed it 99"}); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("no user file: %v", err)
	}
	if h := historyActions(t, s, id); h[len(h)-1] != "protection:rejected" || recordFor(t, s, id).Pending != nil {
		t.Fatalf("journal %v", h)
	}
	f.failure = ""
	if err := change(t, s, id, ProtectionInput{Change: SetFolderPassword, Folder: "/members/", User: "anna", Password: "changed it 99"}); err != nil {
		t.Fatal(err)
	}
}

// TestInterruptedProtectionIsFinished: a change the helper did not finish is
// finished at the next start from the record alone, user files included, or
// ends rejected with the old state.
func TestInterruptedProtectionIsFinished(t *testing.T) {
	s, f, r := guardedFixture(t)
	id, site, ctx := r.Account.ID, siteName(r.Account.ID), context.Background()
	start := func() {
		t.Helper()
		s.mu.Lock()
		err := s.refresh(ctx, true)
		s.mu.Unlock()
		if err != nil {
			t.Fatal(err)
		}
	}
	f.failure = "sites"
	if err := change(t, s, id, protectMembers); !errors.Is(err, ErrRecovery) {
		t.Fatalf("failed apply: %v", err)
	}
	p := recordFor(t, s, id)
	if p.Pending == nil || p.Pending.Action != "protection" || p.Version != 2 || p.Protection != "" || p.ProtectionNext == "" || p.Pending.Target != protectionDigest(p.ProtectionNext) {
		t.Fatalf("not durable: %+v", p)
	}
	if strings.Contains(p.Pending.Target, "$2") || len(webSites([]record{p}, "", nil)[0].Protected) != 1 {
		t.Fatal("a recovery renders another set")
	}
	f.failure, f.ownRealms = "", nil
	start()
	done := recordFor(t, s, id)
	if done.Pending != nil || done.Version != 2 || done.Protection != p.ProtectionNext || done.ProtectionNext != "" || done.Account.Revision != r.Account.Revision+1 || !passwordOf(f, id, "anna", folderPassword) {
		t.Fatalf("not finished: %+v", done)
	}
	if h := historyActions(t, s, id); h[len(h)-1] != "protection:reconciled" {
		t.Fatalf("journal %v", h)
	}
	// Taking the last rule away leaves an empty set, which is finished too.
	f.failure = "sites"
	if err := change(t, s, id, ProtectionInput{Change: UnprotectFolder, Folder: "/members/"}); !errors.Is(err, ErrRecovery) {
		t.Fatalf("failed removal: %v", err)
	}
	if len(f.ownRealms[site]) != 1 {
		t.Fatal("the user file in use went before the config changed")
	}
	f.failure = ""
	start()
	if got := recordFor(t, s, id); got.Pending != nil || got.Protection != "" || len(f.ownRealms[site]) != 0 || siteOf(t, f.sites, id).Protected != nil {
		t.Fatalf("removal not finished: %+v %v", got, f.ownRealms[site])
	}
	// One that now fails its test ends rejected.
	before := recordFor(t, s, id)
	f.failure = "sites"
	if err := change(t, s, id, protectMembers); !errors.Is(err, ErrRecovery) {
		t.Fatalf("failed apply: %v", err)
	}
	f.failure = "sites-reject"
	start()
	if got := recordFor(t, s, id); got.Pending != nil || got.Version != 1 || got.Protection != "" || got.ProtectionNext != "" || got.Account != before.Account || len(f.ownRealms[site]) != 0 {
		t.Fatalf("rejected at start: %+v", got)
	}
	if h := historyActions(t, s, id); h[len(h)-1] != "protection:rejected" {
		t.Fatalf("journal %v", h)
	}
}

// TestProtectionFilesComeBackAtStart: the record is enough to make the user
// files again, and a file no set names goes.
func TestProtectionFilesComeBackAtStart(t *testing.T) {
	s, f, r := guardedFixture(t)
	id, site := r.Account.ID, siteName(r.Account.ID)
	if err := change(t, s, id, protectMembers); err != nil {
		t.Fatal(err)
	}
	want := maps.Clone(f.ownRealms[site])
	f.ownRealms[site] = map[string][]byte{olsweb.OwnRealmFile(site, "/old/", []byte("x:y\n")): []byte("x:y\n")}
	if err := s.ownRealmsAtStart(context.Background(), recordFor(t, s, id)); err != nil || !reflect.DeepEqual(f.ownRealms[site], want) {
		t.Fatalf("%v %v", err, f.ownRealms[site])
	}
}

// TestStoredProtectionIsChecked: a record from before this feature is as it
// was, and a stored set that is not canonical or breaks a rule stops the
// helper instead of reaching the web server.
func TestStoredProtectionIsChecked(t *testing.T) {
	s, _, r := guardedFixture(t)
	id := r.Account.ID
	old, _ := json.Marshal(recordFor(t, s, id))
	if bytes.Contains(old, []byte("protection")) {
		t.Fatalf("a record without rules names them: %s", old)
	}
	if err := change(t, s, id, protectMembers); err != nil {
		t.Fatal(err)
	}
	if err := change(t, s, id, ProtectionInput{Change: BlockAddress, Address: "203.0.113.7/32", Note: "x"}); err != nil {
		t.Fatal(err)
	}
	good := recordFor(t, s, id).Protection
	if !validStoredProtection(id, good) || !validStoredProtection(id, "") {
		t.Fatalf("a good set is refused: %s", good)
	}
	hash := "$2b$08$" + strings.Repeat("a", 53)
	folder := func(path string) string {
		return `{"path":"` + path + `","users":[{"name":"anna","hash":"` + hash + `"}]}`
	}
	for name, bad := range map[string]string{
		"space": good + " ", "empty object": "{}", "unknown key": `{"x":1}`, "twice": good + good,
		"no users":      `{"folders":[{"path":"/members/","users":[]}]}`,
		"plain hash":    strings.Replace(good, "$2b$", "$1$b", 1),
		"costly hash":   strings.Replace(good, "$2b$08", "$2b$31", 1),
		"a line in it":  `{"folders":[` + strings.Replace(folder("/a/"), "anna", `a\nb`, 1) + `]}`,
		"path up":       `{"folders":[` + folder("/../") + `]}`,
		"challenge":     `{"folders":[` + folder("/.well-known/") + `]}`,
		"not sorted":    `{"folders":[` + folder("/b/") + `,` + folder("/a/") + `]}`,
		"nested":        `{"folders":[` + folder("/a/") + `,` + folder("/a/b/") + `]}`,
		"all addresses": `{"blocked":[{"address":"0.0.0.0/0"}]}`,
		"IPv6":          `{"blocked":[{"address":"2001:db8::/32"}]}`,
		"note lines":    `{"blocked":[{"address":"203.0.113.7/32","note":"a\nb"}]}`,
		"twice blocked": `{"blocked":[{"address":"203.0.113.7/32"},{"address":"203.0.113.7/32"}]}`,
	} {
		if validStoredProtection(id, bad) {
			t.Errorf("%s: accepted", name)
		}
	}
	if !validStoredProtection(id, `{"folders":[`+folder("/a/")+`,`+folder("/b/")+`]}`) {
		t.Fatal("the cases' base is refused")
	}
}

// TestProtectedRecordHasItsOwnVersion: a record with a protection set is of
// version 2, whatever its history holds, and a version that is not the
// record's own is refused.
func TestProtectedRecordHasItsOwnVersion(t *testing.T) {
	s, _, r := guardedFixture(t)
	id := r.Account.ID
	store := func(r record) {
		t.Helper()
		raw, _ := json.Marshal(r)
		if err := s.db.Update(func(tx *bolt.Tx) error { return tx.Bucket(accountBucket).Put([]byte(id), raw) }); err != nil {
			t.Fatal(err)
		}
	}
	if err := change(t, s, id, ProtectionInput{Change: BlockAddress, Address: "203.0.113.7/32"}); err != nil {
		t.Fatal(err)
	}
	blocked := recordFor(t, s, id)
	if blocked.Version != 2 {
		t.Fatalf("version %d with a blocked address", blocked.Version)
	}
	for _, version := range []int{0, 1, 3} {
		other := blocked
		other.Version = version
		store(other)
		if _, err := s.records(); !errors.Is(err, ErrRecovery) {
			t.Errorf("version %d with a blocked address: %v", version, err)
		}
	}
	store(blocked)
	if err := change(t, s, id, ProtectionInput{Change: UnblockAddress, Address: "203.0.113.7/32"}); err != nil {
		t.Fatal(err)
	}
	plain := recordFor(t, s, id)
	if plain.Version != 1 {
		t.Fatalf("version %d without a set", plain.Version)
	}
	plain.Version = 2
	store(plain)
	if _, err := s.records(); !errors.Is(err, ErrRecovery) {
		t.Errorf("version 2 without a set: %v", err)
	}
}

// TestLargestProtectionFitsTheRecord: the bound of the record leaves room for
// the largest set the other bounds allow, twice.
func TestLargestProtectionFitsTheRecord(t *testing.T) {
	var p siteProtection
	hash := "$2b$08$" + strings.Repeat("a", 53)
	for i := range olsweb.MaxFoldersPerSite {
		f := storedFolder{Path: fmt.Sprintf("/%02d%s/%s/", i, strings.Repeat("a", 97), strings.Repeat("b", 98))}
		for j := range MaxProtectedUsers / olsweb.MaxFoldersPerSite {
			f.Users = append(f.Users, storedUser{Name: fmt.Sprintf("%d%s", j, strings.Repeat("u", 63)), Hash: hash})
		}
		p.Folders = append(p.Folders, f)
	}
	for i := range olsweb.MaxBlockedNetworks {
		p.Blocked = append(p.Blocked, BlockedNetwork{Address: fmt.Sprintf("200.200.%d.200/32", 100+i), Note: strings.Repeat("<", MaxBlockedNote)})
	}
	encoded := encodeProtection(p)
	quoted, _ := json.Marshal(encoded)
	if !validStoredProtection(strings.Repeat("a", 32), encoded) {
		t.Fatalf("the largest set, %d bytes in the record, is refused", len(quoted))
	}
	t.Logf("%d of %d bytes", len(quoted), maxProtectionBytes)
}

// TestServerCopyListsProtection: accounts.json of a server copy names what a
// person sets again on a new server, and no hash.
func TestServerCopyListsProtection(t *testing.T) {
	s, _, r := guardedFixture(t)
	if err := change(t, s, r.Account.ID, protectMembers); err != nil {
		t.Fatal(err)
	}
	if err := change(t, s, r.Account.ID, ProtectionInput{Change: BlockAddress, Address: "203.0.113.7/32", Note: "Spam"}); err != nil {
		t.Fatal(err)
	}
	indented, err := s.serverCopyAccounts(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var compact bytes.Buffer
	err = json.Compact(&compact, indented)
	b := compact.Bytes()
	if err != nil || !bytes.Contains(b, []byte(`"protected_folders":[{"path":"/members/","users":["anna"]}]`)) || !bytes.Contains(b, []byte(`"blocked_addresses":[{"address":"203.0.113.7/32","note":"Spam"}]`)) || bytes.Contains(b, []byte("$2")) {
		t.Fatalf("%v %s", err, b)
	}
}

func TestProtectionHTTP(t *testing.T) {
	s, _, r := guardedFixture(t)
	id, rev := r.Account.ID, r.Account.Revision
	call := func(method, body string) (int, string) {
		req := httptest.NewRequest(method, "http://unix/v1/accounts/"+id+"/protection", strings.NewReader(body))
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		w := httptest.NewRecorder()
		handler(s).ServeHTTP(w, req)
		return w.Code, w.Body.String()
	}
	wrap := func(fields string) string {
		return fmt.Sprintf(`{"input":{%s,"expected_revision":%d,"reason":"x"},"actor":"test operator"}`, fields, rev)
	}
	for name, body := range map[string]string{
		"unknown key": wrap(`"change":"unprotect_folder","folder":"/members/","hash":"x"`),
		"key twice":   wrap(`"change":"unprotect_folder","folder":"/members/","folder":"/x/"`),
		"bad path":    wrap(`"change":"unprotect_folder","folder":"/members/../"`),
		"bad address": wrap(`"change":"block_address","address":"0.0.0.0/0"`),
		"no actor":    fmt.Sprintf(`{"input":{"change":"unprotect_folder","folder":"/members/","expected_revision":%d,"reason":"x"}}`, rev),
	} {
		if code, out := call("POST", body); code != 400 || !strings.Contains(out, `"invalid"`) {
			t.Errorf("%s: %d %s", name, code, out)
		}
	}
	if code, out := call("POST", wrap(`"change":"unprotect_folder","folder":"/members/"`)); code != 409 || out != `{"error":"protection_refused","reason":"not_protected","detail":"/members/"}`+"\n" {
		t.Fatalf("refusal: %d %s", code, out)
	}
	code, out := call("POST", wrap(`"change":"protect_folder","folder":"/members/","user":"anna","password":"`+folderPassword+`"`))
	if code != 200 || strings.Contains(out, folderPassword) || strings.Contains(out, "$2") {
		t.Fatalf("protect: %d %s", code, out)
	}
	if code, out := call("POST", wrap(`"change":"unprotect_folder","folder":"/members/"`)); code != 409 || !strings.Contains(out, `"conflict"`) {
		t.Fatalf("stale: %d %s", code, out)
	}
	if code, out := call("GET", ""); code != 200 || !strings.Contains(out, `"folders":[{"path":"/members/","users":["anna"]}]`) || strings.Contains(out, "$2") {
		t.Fatalf("read: %d %s", code, out)
	}
}

func TestProtectionClient(t *testing.T) {
	s, f, r := guardedFixture(t)
	h := &http.Client{Transport: brokerTransport{s}}
	c := &client{http: h, slow: h, long: h, configured: true}
	id, ctx := r.Account.ID, context.Background()
	in := protectMembers
	in.ExpectedRevision, in.Reason = r.Account.Revision, "x"
	got, err := c.ChangeProtection(ctx, id, in, "test operator")
	if err != nil || got.Revision != r.Account.Revision+1 {
		t.Fatalf("%v %+v", err, got)
	}
	view, err := c.Protection(ctx, id)
	if err != nil || view.Revision != got.Revision || len(view.Folders) != 1 {
		t.Fatalf("%v %+v", err, view)
	}
	in.ExpectedRevision = got.Revision
	if _, err := c.ChangeProtection(ctx, id, in, "test operator"); !refusedWith(err, RefusedProtected, "/members/") {
		t.Fatalf("a refusal loses its reason: %v", err)
	}
	f.failure = "sites-reject"
	if _, err := c.ChangeProtection(ctx, id, ProtectionInput{Change: UnprotectFolder, Folder: "/members/", ExpectedRevision: got.Revision, Reason: "x"}, "test operator"); !errors.Is(err, ErrWebRejected) {
		t.Fatalf("rejected: %v", err)
	}
	if readProtectionError("rm -rf", "") != nil || readProtectionError(RefusedInside, "a\nb") != nil || !refusedWith(readProtectionError(RefusedInside, "/a/"), RefusedInside, "/a/") {
		t.Fatal("an unknown reason passes")
	}
	// A bad change never leaves the panel.
	bad := in
	bad.Folder = "members"
	if _, err := NewClient("").(ProtectionService).ChangeProtection(ctx, id, bad, "test operator"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("bad: %v", err)
	}
	view.Folders[0].Path = "members"
	if validProtectionView(view, id) || validProtectionView(ProtectionView{AccountID: id, Revision: 1}, id) {
		t.Fatal("a broken answer passes")
	}
}

// TestFolderHashIsOneTheWebServerTakes: the hash keeps the form a converted
// user file is let in with.
func TestFolderHashIsOneTheWebServerTakes(t *testing.T) {
	hash, err := hashFolderPassword(folderPassword)
	if err != nil || !folderHash.MatchString(hash) {
		t.Fatalf("%q %v", hash, err)
	}
	line := []byte("anna:" + hash + "\n")
	if got, users, err := htaccess.NormalizeUserFile(line); err != nil || !bytes.Equal(got, line) || !slices.Equal(users, []string{"anna"}) {
		t.Fatalf("%q %q %v", got, users, err)
	}
}

// TestWholeWebsiteAsksForAPassword is the protection a preview of a pull
// request gets before its first file: every address, and the only one.
func TestWholeWebsiteAsksForAPassword(t *testing.T) {
	s, f, r := guardedFixture(t)
	id := r.Account.ID
	whole := ProtectionInput{Change: ProtectFolder, Folder: WholeWebsite, User: "preview", Password: folderPassword}
	if err := change(t, s, id, protectMembers); err != nil {
		t.Fatal(err)
	}
	if err := change(t, s, id, whole); !refusedWith(err, RefusedAround, "/members/") {
		t.Fatalf("around a protected folder: %v", err)
	}
	if err := change(t, s, id, ProtectionInput{Change: UnprotectFolder, Folder: "/members/"}); err != nil {
		t.Fatal(err)
	}
	if err := change(t, s, id, whole); err != nil {
		t.Fatal(err)
	}
	if !passwordOf(f, id, "preview", folderPassword) || !strings.Contains(vhostOf(t, f, id), "\ncontext / {\n") {
		t.Fatalf("the website is open:\n%s", vhostOf(t, f, id))
	}
	if err := change(t, s, id, protectMembers); !refusedWith(err, RefusedInside, WholeWebsite) {
		t.Fatalf("a folder inside: %v", err)
	}
	view, err := brokerClient(t, s).Protection(context.Background(), id)
	if err != nil || !reflect.DeepEqual(view.Folders, []ProtectedFolder{{Path: WholeWebsite, Users: []string{"preview"}}}) {
		t.Fatalf("the panel's view: %+v %v", view, err)
	}
	if _, problem := ProtectedFolderPath(WholeWebsite); problem == "" {
		t.Fatal("somebody can type the whole website as a folder")
	}
}
