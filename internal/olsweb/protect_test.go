package olsweb

import (
	"fmt"
	"math/rand"
	"net/netip"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func own(path string) ProtectedFolder {
	return ProtectedFolder{Path: path, UserFile: OwnRealmFile("blog", path, []byte("ann:$2b$08$x\n"))}
}

// context is one "context exp:" block of a vhost: it answers what match
// matches and not, when there is one, does not.
type context struct {
	name, body string
	match, not *regexp.Regexp
}

func (c context) answers(path string) bool {
	return c.match.MatchString(path) && (c.not == nil || !c.not.MatchString(path))
}

var startsNotWith = regexp.MustCompile(`\^\(\?!([^()]+)\)`)

// contexts returns a vhost's regex contexts as OpenLiteSpeed tries them:
// sorted by name. Go's regexp has no lookahead: "nothing follows" it writes
// as \z, and the folder a coded address must not start with is asked apart.
func contexts(t *testing.T, conf string) []context {
	t.Helper()
	var out []context
	for _, part := range strings.Split(conf, "\ncontext exp:")[1:] {
		name, body, _ := strings.Cut(part, " {\n")
		body, _, _ = strings.Cut(body, "\n}\n")
		c, pattern := context{name: name, body: body}, strings.Replace(name, `(?!.)`, `\z`, 1)
		if m := startsNotWith.FindStringSubmatch(pattern); m != nil {
			c.not, pattern = regexp.MustCompile("^"+m[1]), strings.Replace(pattern, m[0], "^", 1)
		}
		c.match = regexp.MustCompile(pattern)
		out = append(out, c)
	}
	slices.SortFunc(out, func(a, b context) int { return strings.Compare(a.name, b.name) })
	return out
}

// answering is the body of the context that answers path, or "".
func answering(t *testing.T, conf, path string) string {
	t.Helper()
	for _, c := range contexts(t, conf) {
		if c.answers(path) {
			return c.body
		}
	}
	return ""
}

func vhost(t *testing.T, s Server) string {
	t.Helper()
	files, err := Render(s)
	if err != nil {
		t.Fatal(err)
	}
	return string(files[VhostConfigPath(s.Sites[0].Name)])
}

func TestProtectedFolderAsksForItsPassword(t *testing.T) {
	s := baseServer()
	s.Sites[0].Protected = []ProtectedFolder{own("/members/"), own("/shop/private/")}
	s.Sites[0].PHPFolders = []PHPFolder{{Path: "/members/", Settings: []PHPSetting{{Name: "memory_limit", Value: "128M"}}}}
	conf := vhost(t, s)
	for _, want := range []string{
		"\nrealm sifruno-own1 {\n  userDB  {\n    location              " + own("/members/").UserFile + "\n  }\n}\n",
		"\nrealm sifruno-own2 {\n",
		"\ncontext exp:(?:)" + folderPattern(Folder{Path: "/members/", Hosts: HostsAll}) + " {\n" +
			"  allowBrowse             1\n  realm                   sifruno-own1\n  authName                Protected folder\n  required                valid-user\n" +
			"  accessControl  {\n    allow                 ALL\n  }\n  rewrite  {\n    enable                0\n  }\n  phpIniOverride  {\n",
		// A page kept before the folder was protected is not used again.
		"  noCacheUrl              /members/\n  noCacheUrl              /shop/private/\n}\n",
	} {
		if !strings.Contains(conf, want) {
			t.Errorf("the vhost lacks %q:\n%s", want, conf)
		}
	}
	for _, path := range []string{"/members/", "/members/index.php", "/members/a/b.png", "/members/new\nline"} {
		if !strings.Contains(answering(t, conf, path), "sifruno-own1") {
			t.Errorf("%q does not ask for the password", path)
		}
	}
	// Capitals are another folder on the disk; the challenge is never asked.
	for _, path := range []string{"/", "/members", "/membersonly/", "/Members/", "/x/members/", "/.well-known/acme-challenge/token"} {
		if answering(t, conf, path) != "" {
			t.Errorf("%q is in a context", path)
		}
	}
	if strings.Contains(conf, "\ncontext /members/ {") {
		t.Error("the PHP folder has a context of its own beside the protected one")
	}
}

func TestProtectedFolderBesideConvertedOnes(t *testing.T) {
	realm := func(i int) *FolderRealm { return &FolderRealm{Name: "Old", UserFile: RealmFile("blog", i)} }
	converted := []Folder{
		{Path: "/around/", Hosts: HostsOnly, Networks: []string{"192.0.2.0/24"}, Realm: realm(1)},
		{Path: "/closed/", Hosts: HostsNone},
		{Path: "/own/addresses/", Hosts: HostsOnly, Networks: []string{"198.51.100.0/24"}},
		{Path: "/own/names/", Hosts: HostsAll, Deny: &DenyNames{Names: []string{"secret.txt"}}},
		{Path: "/own/old/", Hosts: HostsAll, Realm: realm(5)},
		{Path: "/same/", Hosts: HostsAll, Realm: realm(6)},
	}
	s := baseServer()
	s.Sites[0].Folders = converted
	before := vhost(t, s)
	s.Sites[0].Protected = []ProtectedFolder{own("/around/in/"), own("/closed/in/"), own("/own/"), own("/same/")}
	conf := vhost(t, s)
	for path, want := range map[string][]string{
		"/around/x":        {"sifruno-realm1", "192.0.2.0/24"},
		"/around/in/x":     {"sifruno-own1", "192.0.2.0/24", "deny                  ALL"},
		"/closed/in/x":     {"allowBrowse             0"},
		"/own/x":           {"sifruno-own3", "allow                 ALL"},
		"/own/addresses/x": {"sifruno-own3", "198.51.100.0/24", "deny                  ALL"},
		"/own/old/x":       {"sifruno-realm5"},
		"/same/x":          {"sifruno-own4"},
		// The closed name is closed to who knows the password, too.
		"/own/names/secret.txt": {"allowBrowse             0"},
		"/own/names/other.txt":  {"sifruno-own3"},
	} {
		body := answering(t, conf, path)
		for _, w := range want {
			if !strings.Contains(body, w) {
				t.Errorf("%s: the context that answers lacks %q:\n%s", path, w, body)
			}
		}
	}
	// Without protected folders nothing of the converted ones changes.
	s.Sites[0].Protected = nil
	if got := vhost(t, s); got != before || strings.Contains(got, "\ncontext exp:(?:)(?s)") || strings.Contains(got, "sifruno-own") {
		t.Error("the converted folders are written another way than before")
	}
}

// A name closed in a folder is closed to everyone, to somebody who passes the
// rule of a folder around it too, on a website without protected folders as on
// one with them. OpenLiteSpeed goes by the contexts' names, so the folders'
// own names must not decide it.
func TestClosedNamesComeBeforeTheFolderAroundThem(t *testing.T) {
	deny := &DenyNames{Names: []string{"secret.txt"}}
	for name, around := range map[string]Folder{
		"password":              {Hosts: HostsAll, Realm: &FolderRealm{Name: "Old", UserFile: RealmFile("blog", 1)}},
		"password and a name":   {Hosts: HostsAll, Realm: &FolderRealm{Name: "Old", UserFile: RealmFile("blog", 1)}, Deny: &DenyNames{Names: []string{"other.txt"}}},
		"some addresses":        {Hosts: HostsOnly, Networks: []string{"192.0.2.0/24"}},
		"all but some":          {Hosts: HostsExcept, Networks: []string{"192.0.2.0/24"}},
		"addresses, a password": {Hosts: HostsOnly, Networks: []string{"192.0.2.0/24"}, Realm: &FolderRealm{Name: "Old", UserFile: RealmFile("blog", 1)}},
	} {
		for _, inner := range []string{"-a/", "0/", "@/", "A.b/", "_/", "b/", "b/c/", "~/"} {
			for with, protected := range map[string][]ProtectedFolder{"": nil, " beside a protected folder": {own("/zz/")}} {
				around.Path = "/a/"
				s := baseServer()
				s.Sites[0].Folders = []Folder{around, {Path: "/a/" + inner, Hosts: HostsAll, Deny: deny}}
				s.Sites[0].Protected = protected
				conf := vhost(t, s)
				for _, path := range []string{"/a/" + inner + "secret.txt", "/a/" + inner + "x/secret.txt", "/a/" + inner + "secret.txt/x"} {
					if answering(t, conf, path) != closedBody {
						t.Errorf("%s%s: %s is not closed", name, with, path)
					}
				}
				for _, path := range []string{"/a/" + inner + "page.txt", "/a/secret.txt"} {
					if got := answering(t, conf, path); got == "" || got == closedBody {
						t.Errorf("%s%s: %s does not get the rule of /a/", name, with, path)
					}
				}
			}
		}
	}
}

const closedBody = "  location                /var/lib/sifruno-suspended/\n  allowBrowse             0\n  accessControl  {\n    allow                 ALL\n    deny                  ALL\n  }\n  rewrite  {\n    enable                0\n  }"

// rulesOfEachKind is a site with one folder of each kind, and its protected
// folders beside and around them.
func rulesOfEachKind() (converted []Folder, protected []ProtectedFolder) {
	realm := func(i int) *FolderRealm { return &FolderRealm{Name: "Old", UserFile: RealmFile("blog", i)} }
	return []Folder{
		{Path: "/closed/", Hosts: HostsNone},
		{Path: "/except/", Hosts: HostsExcept, Networks: []string{"192.0.2.0/24"}},
		{Path: "/names/", Hosts: HostsAll, Deny: &DenyNames{Names: []string{"secret.txt"}}},
		{Path: "/only/", Hosts: HostsOnly, Networks: []string{"192.0.2.0/24"}},
		{Path: "/own/old/", Hosts: HostsOnly, Networks: []string{"192.0.2.0/24"}},
		{Path: "/password/", Hosts: HostsAll, Realm: realm(6)},
	}, []ProtectedFolder{own("/closed/in/"), own("/members.area/"), own("/own/"), own("/password/in/")}
}

// Whatever a folder's context does not match, the closed one directly after
// it does.
func TestFolderRuleIsFollowedByAClosedContext(t *testing.T) {
	s := baseServer()
	converted, protected := rulesOfEachKind()
	for name, own := range map[string][]ProtectedFolder{"converted": nil, "converted and protected": protected} {
		s.Sites[0].Folders, s.Sites[0].Protected = converted, own
		all := contexts(t, vhost(t, s))
		withRule := 0
		for i, c := range all {
			closed := strings.Contains(c.body, "\n  location ") || strings.HasPrefix(c.body, "  location ")
			switch {
			case closed && c.body != closedBody:
				t.Errorf("%s: a context with a location that is not closed: %s\n%s", name, c.name, c.body)
			case closed:
				if slices.ContainsFunc(all, func(o context) bool { return o.name == c.name+"(?:)" }) {
					t.Errorf("%s: a closed context has another one behind it: %s", name, c.name)
				}
			default:
				withRule++
				if i+1 == len(all) || all[i+1].name != c.name+"(?:)" || all[i+1].body != closedBody {
					t.Errorf("%s: no closed context directly after %s", name, c.name)
				}
			}
		}
		// Every folder but the closed ones and the one with names only.
		if want := 4 + len(own) - min(len(own), 1); withRule != want {
			t.Errorf("%s: %d contexts with a rule, want %d", name, withRule, want)
		}
	}
}

// A page the cache kept before a folder had its rule is not shown past it:
// every closed context refuses in its access check, which a kept page passes
// too, and a folder whose rule covers it is not in the cache at all.
func TestKeptPagesMeetTheFolderRules(t *testing.T) {
	converted, protected := rulesOfEachKind()
	var many []Folder
	for i := range MaxFoldersPerSite {
		many = append(many, Folder{Path: fmt.Sprintf("/f%02d/", i) + strings.Repeat("n", 100) + "/" + strings.Repeat("m", 93) + "/", Hosts: HostsNone})
	}
	listed := func(folders []Folder) (out []string) {
		for _, f := range folders {
			out = append(out, f.Path)
		}
		return out
	}
	for name, c := range map[string]struct {
		folders   []Folder
		protected []ProtectedFolder
		want      []string
	}{
		"converted":               {converted, nil, []string{"/closed/", "/except/", "/only/", "/own/old/", "/password/"}},
		"converted and protected": {converted, protected, []string{"/closed/", "/closed/in/", "/except/", "/members.area/", "/only/", "/own/", "/own/old/", "/password/", "/password/in/"}},
		"the same folder":         {converted[:1], []ProtectedFolder{own("/closed/")}, []string{"/closed/"}},
		"names only":              {converted[2:3], nil, nil},
		"as many as can be":       {many, nil, listed(many)},
	} {
		s := baseServer()
		s.Sites[0].Folders, s.Sites[0].Protected = c.folders, c.protected
		conf := vhost(t, s)
		_, cache, _ := strings.Cut(conf, "\nmodule cache {\n")
		cache, _, _ = strings.Cut(cache, "\n}\n")
		var got []string
		for _, line := range strings.Split(cache, "\n") {
			if path, ok := strings.CutPrefix(line, "  noCacheUrl              "); ok {
				got = append(got, path)
			}
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: out of the cache are %q, want %q", name, got, c.want)
		}
		// OpenLiteSpeed's MAX_MODULE_CONFIG_LINES; more are left out.
		if lines := strings.Count(cache, "\n") + 1; lines > 300 {
			t.Errorf("%s: %d cache settings", name, lines)
		}
		for _, x := range contexts(t, conf) {
			_, list, ok := strings.Cut(x.body, "  accessControl  {\n")
			list, _, _ = strings.Cut(list, "  }")
			// A list that allows nothing is a warning, and the config test
			// fails.
			if !ok || !strings.Contains(list, "    allow ") {
				t.Errorf("%s: no allowed list in %s\n%s", name, x.name, x.body)
			}
			if strings.Contains(x.body, "  allowBrowse             0\n") && !strings.Contains(list, "    deny                  ALL\n") {
				t.Errorf("%s: a kept page is not refused by %s\n%s", name, x.name, x.body)
			}
		}
	}
}

// An address that spells a folder in percent codes, still after it has been
// decoded, is closed; every other one with a percent sign is left alone.
func TestCodedAddressesAreClosed(t *testing.T) {
	s := baseServer()
	s.Sites[0].Folders, s.Sites[0].Protected = rulesOfEachKind()
	conf := vhost(t, s)
	for _, path := range []string{
		"/%6dembers.area/", "/%6Dembers.area/a.txt", "/members%2earea/a.txt", "/members%2Earea/a/b", "/members.area%2fa.txt", "/%2Fmembers.area/a.txt", "/%6d%65%6d%62%65%72%73%2e%61%72%65%61%2f",
		"/%2e/members.area/a.txt", "/free/%2e%2e/members.area/a.txt", "/free/.%2e/members.area/a.txt", "/free/%2E./members.area/", "/free%2f..%2fmembers.area/a.txt", "/own/old/%2e%2e/a.txt", "/free/%2e%2e",
		"/exc%65pt/a.txt", "/onl%79/a.txt", "/p%61ssword/a.txt",
		// The inner folder's rule is not the outer one's.
		"/own/%6fld/a.txt", "/password/%69n/a.txt", "/password%2fin/a.txt",
	} {
		if got := answering(t, conf, path); got != closedBody {
			t.Errorf("%s is not closed:\n%s", path, got)
		}
	}
	for path, want := range map[string]string{
		"/members.area/50%25/a%20b.txt": "sifruno-own2", "/members.area/%6d.txt": "sifruno-own2", "/password/%61.txt": "sifruno-realm6", "/own/old/%61.txt": "192.0.2.0/24",
		"/free/caf%C3%A9.jpg": "", "/free/100%": "", "/free/members.area%2fa.txt": "", "/%6dembersXarea/": "", "/%6dembers.area": "", "/free/...%2f": "", "/free/a.%2f": "",
		"/.well-known/acme-challenge/token": "",
	} {
		if got := answering(t, conf, path); (want == "") != (got == "") || !strings.Contains(got, want) {
			t.Errorf("%s: want %q:\n%s", path, want, got)
		}
	}
	// A site whose folders let nobody in, or have closed names only, needs none.
	s.Sites[0].Folders, s.Sites[0].Protected = []Folder{{Path: "/closed/", Hosts: HostsNone}, {Path: "/names/", Hosts: HostsAll, Deny: &DenyNames{Names: []string{"secret.txt"}}}}, nil
	if got := contexts(t, vhost(t, s)); len(got) != 2 {
		t.Errorf("%d contexts, want 2", len(got))
	}
}

func TestPHPFoldersFollowTheInnerFolder(t *testing.T) {
	setting := []PHPSetting{{Name: "memory_limit", Value: "128M"}}
	s := baseServer()
	s.Sites[0].Folders = []Folder{{Path: "/old/", Hosts: HostsOnly, Networks: []string{"192.0.2.0/24"}}, {Path: "/own/old/", Hosts: HostsOnly, Networks: []string{"192.0.2.0/24"}}}
	s.Sites[0].Protected = []ProtectedFolder{own("/old/own/"), own("/own/")}
	for _, p := range []string{"/free/", "/old/own/", "/old/own/deep/", "/own/", "/own/old/", "/own/sub/"} {
		s.Sites[0].PHPFolders = append(s.Sites[0].PHPFolders, PHPFolder{Path: p, Settings: setting})
	}
	if got, want := ShadowedPHPFolders(s.Sites[0]), []string{"/old/own/deep/", "/own/sub/"}; !slices.Equal(got, want) {
		t.Errorf("shadowed = %v, want %v", got, want)
	}
	conf := vhost(t, s)
	if got := strings.Count(conf, "\n  phpIniOverride  {\n"); got != 4 {
		t.Errorf("%d contexts carry PHP settings, want 4:\n%s", got, conf)
	}
}

func TestProtectedFolderChecks(t *testing.T) {
	good := own("/members/")
	many := func(n int) (out []ProtectedFolder) {
		for i := range n {
			out = append(out, own(fmt.Sprintf("/f%02d/", i)))
		}
		return
	}
	for name, c := range map[string]struct {
		folders   []Folder
		protected []ProtectedFolder
		field     string
	}{
		"no slash at end":   {nil, []ProtectedFolder{own("/members")}, "site.protected[0].path"},
		"dot dot":           {nil, []ProtectedFolder{own("/a/../b/")}, "site.protected[0].path"},
		"doubled slash":     {nil, []ProtectedFolder{own("/a//b/")}, "site.protected[0].path"},
		"percent":           {nil, []ProtectedFolder{own("/a%20b/")}, "site.protected[0].path"},
		"space":             {nil, []ProtectedFolder{own("/a b/")}, "site.protected[0].path"},
		"brace":             {nil, []ProtectedFolder{own("/a{/")}, "site.protected[0].path"},
		"new line":          {nil, []ProtectedFolder{own("/a\n/")}, "site.protected[0].path"},
		"challenge":         {nil, []ProtectedFolder{own("/.well-known/")}, "site.protected[0].path"},
		"order":             {nil, []ProtectedFolder{own("/b/"), own("/a/")}, "site.protected[1].path"},
		"twice":             {nil, []ProtectedFolder{good, good}, "site.protected[1].path"},
		"inside another":    {nil, []ProtectedFolder{own("/a/"), own("/a-b/"), own("/a/b/")}, "site.protected[1].path"},
		"inside, in order":  {nil, []ProtectedFolder{own("/a/"), own("/a/b/")}, "site.protected[1].path"},
		"another site":      {nil, []ProtectedFolder{{Path: "/a/", UserFile: OwnRealmFile("shop", "/a/", nil)}}, "site.protected[0].user_file"},
		"a converted file":  {nil, []ProtectedFolder{{Path: "/a/", UserFile: RealmFile("blog", 1)}}, "site.protected[0].user_file"},
		"a file not its":    {nil, []ProtectedFolder{{Path: "/a/", UserFile: RealmRoot + "/blog/../own-" + strings.Repeat("0", 32) + ".htpasswd"}}, "site.protected[0].user_file"},
		"one file for two":  {nil, []ProtectedFolder{good, {Path: "/z/", UserFile: good.UserFile}}, "site.protected[1].user_file"},
		"too many":          {nil, many(MaxFoldersPerSite + 1), "site.protected"},
		"too many together": {[]Folder{{Path: "/old/", Hosts: HostsNone}}, many(MaxFoldersPerSite), "site.protected"},
	} {
		err := CheckProtected("blog", c.folders, c.protected)
		if fe, ok := err.(*FieldError); !ok || fe.Field != c.field {
			t.Errorf("%s: %v, want an error for %s", name, err, c.field)
		}
	}
	if err := CheckProtected("blog", nil, many(MaxFoldersPerSite)); err != nil {
		t.Error(err)
	}
	s := baseServer()
	s.Sites[0].Protected = []ProtectedFolder{own("/.git/")}
	if Validate(s) == nil {
		t.Error("a site with a refused folder is rendered")
	}
}

func TestOwnRealmFile(t *testing.T) {
	a := OwnRealmFile("blog", "/a/", []byte("x"))
	if !strings.HasPrefix(a, RealmRoot+"/blog/own-") || !IsOwnRealmName(strings.TrimPrefix(a, RealmRoot+"/blog/")) {
		t.Error(a)
	}
	for _, b := range []string{OwnRealmFile("blog", "/a/", []byte("y")), OwnRealmFile("blog", "/b/", []byte("x"))} {
		if a == b {
			t.Error("two files with one name")
		}
	}
	for _, name := range []string{"realm1.htpasswd", "own-.htpasswd", "own-" + strings.Repeat("g", 32) + ".htpasswd", "own-" + strings.Repeat("0", 32) + ".htpasswd\n"} {
		if IsOwnRealmName(name) {
			t.Errorf("%q is taken for a protected folder's file", name)
		}
	}
}

// rules returns the lines of the vhost's rewrite rules.
func rules(t *testing.T, conf string) []string {
	t.Helper()
	_, in, ok := strings.Cut(conf, "<<<END_rules\n")
	if !ok {
		t.Fatal("no rules")
	}
	in, _, _ = strings.Cut(in, "  END_rules\n")
	return strings.Split(strings.TrimSuffix(in, "\n"), "\n")
}

func TestBlockedAddressesComeFirst(t *testing.T) {
	s := baseServer()
	s.Sites[0].Redirects = []Redirect{{Path: "/old", Target: "https://example.com/new", Status: 301}}
	s.Sites[0].Blocked = []string{"198.51.100.0/24", "203.0.113.7/32"}
	conf := vhost(t, s)
	got := rules(t, conf)
	want := []string{
		`RewriteCond %{REMOTE_ADDR} ^198\.51\.100\. [OR]`,
		`RewriteCond %{REMOTE_ADDR} ^203\.0\.113\.7$`,
		`RewriteRule .* - [F,L]`,
		denyRules[0],
	}
	if len(got) < len(want) || !slices.Equal(got[:len(want)], want) {
		t.Errorf("rules:\n%s", strings.Join(got, "\n"))
	}
	// Nothing but the rewrite rules changes: OpenLiteSpeed's own list would
	// refuse the certificate challenge too.
	s.Sites[0].Blocked = nil
	if plain := vhost(t, s); strings.Replace(conf, strings.Join(want[:3], "\n")+"\n", "", 1) != plain {
		t.Error("blocked addresses change more than the vhost's first rule")
	}
	// A suspended site refuses everybody already.
	s.Sites[0].Suspended = true
	suspended := vhost(t, s)
	s.Sites[0].Blocked = []string{"198.51.100.0/24"}
	s.Sites[0].Protected = []ProtectedFolder{own("/members/")}
	if vhost(t, s) != suspended {
		t.Error("the access rules change a suspended site")
	}
}

func TestBlockedAddressesOfAnApp(t *testing.T) {
	s := baseServer()
	s.Sites[0].App = &App{Name: strings.Repeat("a", 32), Socket: AppSocketDir + "/1001.sock"}
	s.Sites[0].Protected = []ProtectedFolder{own("/members/")}
	plain := vhost(t, s)
	if strings.Contains(plain, "accessControl") || strings.Contains(plain, "own1") || strings.Contains(plain, "noCacheUrl") {
		t.Errorf("an app's site has the rules of public_html:\n%s", plain)
	}
	s.Sites[0].Blocked = []string{"198.51.100.0/24", "203.0.113.7/32"}
	conf := vhost(t, s)
	if got := rules(t, conf); got[0] != `RewriteCond %{REMOTE_ADDR} ^198\.51\.100\. [OR]` || got[2] != suspendedRules[0] {
		t.Errorf("rules:\n%s", strings.Join(got, "\n"))
	}
	// A WebSocket meets its context's list only, and the challenge below the
	// context must not take the list over.
	_, root, _ := strings.Cut(conf, "\ncontext / {\n")
	root, _, _ = strings.Cut(root, "\n}\n")
	if !strings.Contains(root, "  accessControl  {\n    allow                 ALL\n    deny                  198.51.100.0/24, 203.0.113.7\n  }") {
		t.Errorf("the app's context lets a blocked WebSocket in:\n%s", root)
	}
	_, challenge, _ := strings.Cut(conf, "\ncontext "+acmeChallengeURI+" {\n")
	challenge, _, _ = strings.Cut(challenge, "\n}\n")
	if !strings.Contains(challenge, "  accessControl  {\n    allow                 ALL\n  }") {
		t.Errorf("the challenge is closed to blocked addresses:\n%s", challenge)
	}
}

func TestBlockedChecks(t *testing.T) {
	var many []string
	for i := range MaxBlockedNetworks + 1 {
		many = append(many, fmt.Sprintf("192.0.2.%d/32", i+100))
	}
	if err := CheckBlocked(many[:MaxBlockedNetworks]); err != nil {
		t.Error(err)
	}
	for name, networks := range map[string][]string{
		"too many":         many,
		"everyone":         {"0.0.0.0/0"},
		"too wide":         {"10.0.0.0/7"},
		"not its start":    {"198.51.100.9/24"},
		"no prefix length": {"198.51.100.9"},
		"IPv6":             {"2001:db8::/32"},
		"mapped":           {"::ffff:198.51.100.0/120"},
		"order":            {"203.0.113.0/24", "198.51.100.0/24"},
		"twice":            {"203.0.113.0/24", "203.0.113.0/24"},
		"a rule in it":     {"203.0.113.0/24\nRewriteRule .* - [L]"},
	} {
		if _, ok := CheckBlocked(networks).(*FieldError); !ok {
			t.Errorf("%s is accepted", name)
		}
	}
	s := baseServer()
	s.Sites[0].Blocked = []string{"198.51.100.0/24"}
	s.Listeners = append(s.Listeners, Listener{Name: "six", Address: "2001:db8::1", Port: 8080})
	if Validate(s) == nil {
		t.Error("an IPv6 listener is accepted, where the addresses look another way")
	}
}

// TestAddressPattern compares the expression with the network itself, for
// every length, at its edges and at random addresses.
func TestAddressPattern(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	number := func(a netip.Addr) uint32 {
		b := a.As4()
		return uint32(b[0])<<24 | uint32(b[1])<<16 | uint32(b[2])<<8 | uint32(b[3])
	}
	address := func(n uint32) netip.Addr {
		return netip.AddrFrom4([4]byte{byte(n >> 24), byte(n >> 16), byte(n >> 8), byte(n)})
	}
	for bits := MinBlockedBits; bits <= 32; bits++ {
		for range 300 {
			p := netip.PrefixFrom(address(r.Uint32()), bits).Masked()
			re := regexp.MustCompile(addressPattern(p))
			first := number(p.Addr())
			last := first + uint32(1<<(32-bits)-1)
			try := []uint32{first, last, first - 1, last + 1, first ^ 1<<31, 0, 1<<32 - 1}
			for range 20 {
				try = append(try, r.Uint32(), first+uint32(r.Int63n(1<<(32-bits))), first^1<<r.Intn(32))
			}
			for _, n := range try {
				if a := address(n); re.MatchString(a.String()) != p.Contains(a) {
					t.Fatalf("%s matches %s: %v, in the network: %v", re, a, !p.Contains(a), p.Contains(a))
				}
			}
		}
	}
	for network, want := range map[string]string{
		"10.0.0.0/8":        `^10\.`,
		"172.16.0.0/12":     `^172\.(?:1[6-9]|2[0-9]|3[0-1])\.`,
		"192.0.2.128/25":    `^192\.0\.2\.(?:12[8-9]|13[0-9]|14[0-9]|15[0-9]|16[0-9]|17[0-9]|18[0-9]|19[0-9]|20[0-9]|21[0-9]|22[0-9]|23[0-9]|24[0-9]|25[0-5])$`,
		"203.0.113.7/32":    `^203\.0\.113\.7$`,
		"203.0.113.4/31":    `^203\.0\.113\.(?:[4-5])$`,
		"198.51.100.252/30": `^198\.51\.100\.(?:25[2-5])$`,
	} {
		if got := addressPattern(netip.MustParsePrefix(network)); got != want {
			t.Errorf("%s: %s, want %s", network, got, want)
		}
	}
}

// A whole website behind a password keeps its own rewriting and its folders'
// settings, and every rule of its files asks for the password as well.
func TestWholeSiteAsksForItsPassword(t *testing.T) {
	s := baseServer()
	s.Sites[0].Protected = []ProtectedFolder{own(WholeSite)}
	s.Sites[0].PHPFolders = []PHPFolder{{Path: "/blog/", Settings: []PHPSetting{{Name: "memory_limit", Value: "128M"}}}}
	s.Sites[0].Folders = []Folder{{Path: "/office/", Hosts: HostsOnly, Networks: []string{"203.0.113.0/24"}}, {Path: "/storage/", Hosts: HostsNone}}
	conf := vhost(t, s)
	for _, want := range []string{
		"\nrealm sifruno-own1 {\n  userDB  {\n    location              " + own(WholeSite).UserFile + "\n  }\n}\n",
		"\ncontext / {\n  allowBrowse             1\n  realm                   sifruno-own1\n  authName                Protected website\n  required                valid-user\n}\n",
		"\ncontext /blog/ {\n  allowBrowse             1\n  phpIniOverride  {\n",
		"  noCacheUrl              /\n",
		"  autoLoadHtaccess        1\n",
	} {
		if !strings.Contains(conf, want) {
			t.Errorf("not in the vhost: %q", want)
		}
	}
	if body := answering(t, conf, "/office/plan.html"); !strings.Contains(body, "realm                   sifruno-own1") || !strings.Contains(body, "203.0.113.0/24") {
		t.Errorf("a folder with an address rule:\n%s", body)
	}
	if body := answering(t, conf, "/storage/x"); !strings.Contains(body, "allowBrowse             0") {
		t.Errorf("a closed folder:\n%s", body)
	}
	if body := answering(t, conf, "/index.html"); body != "" {
		t.Errorf("an ordinary address meets a regex context:\n%s", body)
	}
	if got := ShadowedPHPFolders(s.Sites[0]); len(got) != 0 {
		t.Errorf("shadowed folders: %v", got)
	}
}

func TestWholeSiteStandsAlone(t *testing.T) {
	if err := CheckProtected("blog", nil, []ProtectedFolder{own(WholeSite)}); err != nil {
		t.Fatal(err)
	}
	if CheckProtected("blog", nil, []ProtectedFolder{own(WholeSite), own("/members/")}) == nil {
		t.Fatal("a folder inside a whole protected website was let in")
	}
	if ValidFolderPath(WholeSite) {
		t.Fatal("the site root is no folder")
	}
}
