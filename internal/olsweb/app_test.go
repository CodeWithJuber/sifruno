package olsweb

import (
	"strings"
	"testing"
)

const testApp = "0123456789abcdef0123456789abcdef"

func appServer() Server {
	s := baseServer()
	s.Sites = s.Sites[:2] // blog and legacy
	s.Sites[0].App = &App{Name: testApp, Socket: AppSocketDir + "/20000.sock"}
	return s
}

// A site whose app answers names no path of its tenant, runs no PHP and
// reads no .htaccess; its neighbour stays as it was.
func TestAppSiteServesNothingOfPublicHTML(t *testing.T) {
	s := appServer()
	s.Sites[0].PHPSettings = []PHPSetting{{Name: "memory_limit", Value: "128M"}}
	s.Sites[0].HtaccessRedirects = []HtaccessRedirect{{Prefix: "/a", Target: "/moved-away", Status: 301}}
	files, err := Render(s)
	if err != nil {
		t.Fatal(err)
	}
	conf := string(files[VhostConfigPath("blog")])
	for _, no := range []string{"/home/", "lsapi", "scripthandler", "phpIniOverride", "/moved-away", "autoLoadHtaccess        1", "ls_enabled              1"} {
		if strings.Contains(conf, no) {
			t.Errorf("the config of a site with an app holds %q:\n%s", no, conf)
		}
	}
	for _, yes := range []string{"address                 uds://run/sifruno-apps/20000.sock", "websocket / {\n  address                 /run/sifruno-apps/20000.sock\n",
		"RequestHeader unset X-Forwarded-For\n", "context " + acmeChallengeURI, "autoLoadHtaccess        0", TLSRoot + "/blog/fullchain.pem"} {
		if !strings.Contains(conf, yes) {
			t.Errorf("the config of a site with an app lacks %q:\n%s", yes, conf)
		}
	}
	main := string(files[ServerConfigPath])
	block, _, _ := strings.Cut(main[strings.Index(main, "virtualhost sifruno-blog"):], "}")
	if strings.Contains(block, "/home/") || !strings.Contains(block, "enableScript            0") {
		t.Errorf("the server's block of a site with an app: %s", block)
	}
	if strings.Contains(main, testApp) {
		t.Error("the app's name is a secret of the site's own file, not of the server's")
	}
	s.Sites[0].App, s.Sites[0].PHPSettings, s.Sites[0].HtaccessRedirects = nil, nil, nil
	plain, err := Render(s)
	if err != nil {
		t.Fatal(err)
	}
	if string(plain[VhostConfigPath("legacy")]) != string(files[VhostConfigPath("legacy")]) {
		t.Error("the other site's config changed with the app")
	}
}

// A suspended site refuses everything, its app's address included.
func TestSuspendedAppSiteHasNoWayToTheApp(t *testing.T) {
	s := appServer()
	s.Sites[0].Suspended = true
	files, err := Render(s)
	if err != nil {
		t.Fatal(err)
	}
	conf := string(files[VhostConfigPath("blog")])
	if strings.Contains(conf, "sifruno-apps") || strings.Contains(conf, testApp) || !strings.Contains(conf, "RewriteRule .* - [F,L]") {
		t.Errorf("a suspended site with an app:\n%s", conf)
	}
}

func TestAppNamesAndSocketsAreChecked(t *testing.T) {
	for name, app := range map[string]App{
		"empty":            {},
		"short name":       {Name: "abc", Socket: AppSocketDir + "/20000.sock"},
		"name with a line": {Name: testApp[:31] + "\n", Socket: AppSocketDir + "/20000.sock"},
		"upper case":       {Name: strings.ToUpper(testApp), Socket: AppSocketDir + "/20000.sock"},
		"other folder":     {Name: testApp, Socket: "/run/other/20000.sock"},
		"climbs out":       {Name: testApp, Socket: AppSocketDir + "/../20000.sock"},
		"no uid":           {Name: testApp, Socket: AppSocketDir + "/x.sock"},
		"tcp":              {Name: testApp, Socket: "127.0.0.1:3306"},
	} {
		s := appServer()
		s.Sites[0].App = &app
		_, err := Render(s)
		if err == nil {
			t.Errorf("%s: taken", name)
		} else if app.Name != "" && strings.Contains(err.Error(), app.Name) {
			t.Errorf("%s: the error holds the name: %v", name, err)
		}
	}
	for name, app := range map[string]App{
		"same name":   {Name: testApp, Socket: AppSocketDir + "/20001.sock"},
		"same socket": {Name: strings.Repeat("a", 32), Socket: AppSocketDir + "/20000.sock"},
	} {
		s := appServer()
		s.Sites[1].App = &app
		if _, err := Render(s); err == nil {
			t.Errorf("two sites with the %s: taken", name)
		} else if strings.Contains(err.Error(), testApp) {
			t.Errorf("%s: the error holds the name: %v", name, err)
		}
	}
}
