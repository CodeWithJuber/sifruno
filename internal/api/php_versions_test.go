package api

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"sifruno/internal/cpsource"
	"sifruno/internal/hostaccounts"
	"sifruno/internal/olsweb"
	"sifruno/internal/wizard"
)

// The broker fakes' PHP versions. sitesBroker installs a version by
// writing its lsphp where installedPHP looks (phpRoot), unless phpErr is
// set, and answers its status with phpInstalling running, or phpStatusErr;
// migrationSpy has every version.
var (
	phpErr        error
	phpInstall    []string
	phpInstalling string
	phpStatusErr  error
)

func (b *sitesBroker) PHPStatus(context.Context) (hostaccounts.PHPStatus, error) {
	if phpStatusErr != nil {
		return hostaccounts.PHPStatus{}, phpStatusErr
	}
	return hostaccounts.PHPStatus{Installed: installedPHP(), Installable: olsweb.PHPVersions, Installing: phpInstalling, Recent: []hostaccounts.PHPEvent{}}, nil
}

func (b *sitesBroker) InstallPHP(_ context.Context, in hostaccounts.PHPInstallInput, actor string) (hostaccounts.PHPInstallResult, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	phpInstall = append(phpInstall, in.Version+" "+in.Reason+" "+actor)
	if phpErr != nil {
		return hostaccounts.PHPInstallResult{}, phpErr
	}
	bin := filepath.Join(phpRoot, "lsphp"+strings.ReplaceAll(in.Version, ".", ""), "bin")
	if err := os.RemoveAll(bin); err != nil {
		return hostaccounts.PHPInstallResult{}, err
	}
	if err := os.MkdirAll(bin, 0o755); err != nil {
		return hostaccounts.PHPInstallResult{}, err
	}
	if err := os.WriteFile(filepath.Join(bin, "lsphp"), nil, 0o755); err != nil {
		return hostaccounts.PHPInstallResult{}, err
	}
	return hostaccounts.PHPInstallResult{Version: in.Version, Installed: installedPHP()}, nil
}

func (m *migrationSpy) PHPStatus(context.Context) (hostaccounts.PHPStatus, error) {
	return hostaccounts.PHPStatus{Installed: olsweb.PHPVersions, Installable: olsweb.PHPVersions, Recent: []hostaccounts.PHPEvent{}}, nil
}

func (m *migrationSpy) InstallPHP(_ context.Context, in hostaccounts.PHPInstallInput, _ string) (hostaccounts.PHPInstallResult, error) {
	return hostaccounts.PHPInstallResult{Version: in.Version, Installed: olsweb.PHPVersions}, nil
}

func TestSiteSettingsListAndInstallPHPVersions(t *testing.T) {
	f, _, _, _, site := actionsFixture(t)
	phpErr, phpInstall = nil, nil
	cookie, csrf := websiteSignIn(t, f)
	one := decodeDetail(t, websiteRequest(f.handler, "GET", "/api/v1/websites/sites/"+site.AccountID, nil, cookie, ""))
	if !slices.Equal(one.PHPVersions, []string{"8.2", "8.3"}) || !slices.Equal(one.PHPInstallable, []string{"7.4", "8.0", "8.1", "8.4"}) {
		t.Fatalf("listed %v, installable %v", one.PHPVersions, one.PHPInstallable)
	}
	for _, tc := range []struct {
		body   map[string]any
		status int
		detail string
	}{
		{map[string]any{"version": "7.3"}, 422, "version must be one of 7.4, 8.0, 8.1, 8.2, 8.3, 8.4: the PHP versions this server can install."},
		{map[string]any{"version": "5.6"}, 422, "version must be one of 7.4, 8.0, 8.1, 8.2, 8.3, 8.4: the PHP versions this server can install."},
		{map[string]any{}, 422, "version must be one of 7.4, 8.0, 8.1, 8.2, 8.3, 8.4: the PHP versions this server can install."},
		{map[string]any{"version": "8.3"}, 409, "PHP 8.3 is already installed on this server, so nothing was installed. Change a website to it under PHP version."},
	} {
		w := websiteRequest(f.handler, "POST", phpInstallPath, tc.body, cookie, csrf)
		if w.Code != tc.status || problemDetail(t, w) != tc.detail {
			t.Fatalf("%v: %d %s", tc.body, w.Code, w.Body.String())
		}
	}
	if w := websiteRequest(f.handler, "POST", phpInstallPath, map[string]any{"version": "7.4", "packages": "bash"}, cookie, csrf); w.Code != 400 && w.Code != 422 {
		t.Fatalf("an extra key: %d %s", w.Code, w.Body.String())
	}
	if w := websiteRequest(f.handler, "POST", phpInstallPath, map[string]any{"version": "7.4"}, cookie, ""); w.Code != 403 {
		t.Fatalf("without CSRF: %d %s", w.Code, w.Body.String())
	}
	if len(phpInstall) != 0 {
		t.Fatalf("a refused request reached the broker: %q", phpInstall)
	}
	w := websiteRequest(f.handler, "POST", phpInstallPath, map[string]any{"version": "7.4"}, cookie, csrf)
	var done PHPInstalled
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &done) != nil || done.Version != "7.4" || !slices.Equal(done.Installed, []string{"7.4", "8.2", "8.3"}) || !slices.Equal(done.Installable, []string{"8.0", "8.1", "8.4"}) {
		t.Fatalf("install: %d %s", w.Code, w.Body.String())
	}
	if !slices.Equal(phpInstall, []string{"7.4 " + phpInstallReason + " local-operator"}) {
		t.Fatalf("broker asked %q", phpInstall)
	}
	// Then the site can change to it.
	got := decodeDetail(t, websiteRequest(f.handler, "POST", sitePath(site, "php"), map[string]any{"php_version": "7.4", "expected_revision": site.Revision}, cookie, csrf))
	if got.PHPVersion != "7.4" || !slices.Contains(got.PHPVersions, "7.4") {
		t.Fatalf("after the change: %+v", got)
	}
	for err, want := range map[error]struct {
		status    int
		detail    string
		technical string
	}{
		&hostaccounts.PHPInstallError{Detail: "Error: Unable to find a match: lsphp80-intl"}: {422, "PHP 8.0 was not installed: the server's package manager (dnf) failed. Check that this server reaches its package repositories (LiteSpeed's, EPEL and Remi), then try again; Technical details has dnf's own words.", "dnf: Error: Unable to find a match: lsphp80-intl"},
		hostaccounts.ErrConflict:    {409, "Another PHP version is being installed on this server, and one install runs at a time, so nothing was installed. Wait a few minutes, reload the page, then try again.", "account service: native account identity or revision conflict"},
		hostaccounts.ErrUnavailable: {503, "The account service did not answer, so the panel cannot tell whether PHP 8.0 was installed. Reload the page in a few minutes to see the installed versions.", "account service: native account service unavailable"},
	} {
		phpErr = err
		w := websiteRequest(f.handler, "POST", phpInstallPath, map[string]any{"version": "8.0"}, cookie, csrf)
		if w.Code != want.status || problemDetail(t, w) != want.detail || problemTechnical(t, w) != want.technical {
			t.Fatalf("%v: %d %s", err, w.Code, w.Body.String())
		}
	}
	phpErr = nil
}

// The New website form reads which PHP versions this server has, which it
// can still install and which one an install is running for, before
// anything is made. When the account service does not answer, the
// installed versions are still listed and none is shown as installing.
func TestNewWebsiteFormReadsThePHPVersions(t *testing.T) {
	f, _, _, _, _ := actionsFixture(t)
	cookie, _ := websiteSignIn(t, f)
	t.Cleanup(func() { phpInstalling, phpStatusErr = "", nil })
	for _, c := range []struct {
		installing string
		statusErr  error
		want       string
	}{
		{"8.4", nil, `{"installable":["7.4","8.0","8.1","8.4"],"installed":["8.2","8.3"],"installing":"8.4"}`},
		{"", nil, `{"installable":["7.4","8.0","8.1","8.4"],"installed":["8.2","8.3"],"installing":""}`},
		{"8.4", hostaccounts.ErrUnavailable, `{"installable":["7.4","8.0","8.1","8.4"],"installed":["8.2","8.3"],"installing":""}`},
	} {
		phpInstalling, phpStatusErr = c.installing, c.statusErr
		w := websiteRequest(f.handler, "GET", phpInstallPath, nil, cookie, "")
		var got map[string]any
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil {
			t.Fatalf("%+v: %d %s", c, w.Code, w.Body.String())
		}
		delete(got, "$schema")
		raw, _ := json.Marshal(got) // keys in name order
		if string(raw) != c.want {
			t.Fatalf("%+v: %s", c, raw)
		}
	}
	if w := websiteRequest(f.handler, "GET", phpInstallPath, nil, nil, ""); w.Code == 200 {
		t.Fatalf("signed out: %d %s", w.Code, w.Body.String())
	}
}

func TestChangingToAPHPVersionNotInstalledSaysSo(t *testing.T) {
	f, _, broker, _, site := actionsFixture(t)
	cookie, csrf := websiteSignIn(t, f)
	broker.changeErr = hostaccounts.ErrPHPMissing
	w := websiteRequest(f.handler, "POST", sitePath(site, "php"), map[string]any{"php_version": "8.0", "expected_revision": site.Revision}, cookie, csrf)
	if w.Code != 409 || problemDetail(t, w) != "PHP 8.0 is not installed on this server, so the site kept PHP 8.3. Install it under Install another PHP version, then change the site to it." {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
}

func TestTheMoveSummarySaysWhetherEachSitesPHPIsInstalled(t *testing.T) {
	dir := t.TempDir()
	old := phpRoot
	phpRoot = dir
	t.Cleanup(func() { phpRoot = old })
	for _, v := range []string{"81", "83"} {
		if err := os.MkdirAll(filepath.Join(dir, "lsphp"+v, "bin"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "lsphp"+v, "bin", "lsphp"), nil, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	got := migrationAccounts([]cpsource.Account{
		{User: "old", Domain: "old.example.test", PHPSource: "ea-php74"},
		{User: "new", Domain: "new.example.test", PHPSource: "ea-php83"},
		{User: "older", Domain: "older.example.test", PHPSource: "ea-php56"},
		{User: "quiet", Domain: "quiet.example.test"},
	})
	want := []MigrationPHP{
		{PHP: "7.4", PHPExact: true, PHPInstalled: false, PHPNearest: "8.1"},
		{PHP: "8.3", PHPExact: true, PHPInstalled: true, PHPNearest: "8.3"},
		{PHP: "7.4", PHPExact: false, PHPInstalled: false, PHPNearest: "8.1"},
		{PHP: "8.3", PHPExact: false, PHPInstalled: true, PHPNearest: "8.3"},
	}
	for i, a := range got {
		if a.MigrationPHP != want[i] {
			t.Errorf("%s: %+v, want %+v", a.User, a.MigrationPHP, want[i])
		}
	}
	raw, _ := json.Marshal(got[0])
	if !strings.Contains(string(raw), `"php_source":"ea-php74","php":"7.4","php_exact":true,"php_installed":false,"php_nearest":"8.1"`) {
		t.Fatalf("%s", raw)
	}
	src := migrationSource(hostaccounts.Migration{ID: testSourceID, Via: hostaccounts.ViaArchive, Archive: &hostaccounts.MigrationArchive{User: "old", Domain: "old.example.test", PHPSource: "ea-php80"}})
	if src.PHP == nil || *src.PHP != (MigrationPHP{PHP: "8.0", PHPExact: true, PHPNearest: "8.1"}) {
		t.Fatalf("archive: %+v", src.PHP)
	}
}

func TestStartMigrationPassesThePHPChoice(t *testing.T) {
	f, runner, spy := migrationFixture(t)
	spy.pinned = true
	cookie, csrf := websiteSignIn(t, f)
	base := "/api/v1/websites/migrations"
	if w := websiteRequest(f.handler, "POST", base, map[string]any{"source": testSourceID, "username": "shopone", "php": "keep"}, cookie, csrf); w.Code != 422 {
		t.Fatalf("an unknown choice: %d %s", w.Code, w.Body.String())
	}
	w := websiteRequest(f.handler, "POST", base, map[string]any{"source": testSourceID, "username": "shopone", "php": "nearest"}, cookie, csrf)
	var started websiteJobBody
	if w.Code != 202 || json.Unmarshal(w.Body.Bytes(), &started) != nil || started.Job.Migration == nil || started.Job.Migration.PHPChoice != wizard.PHPNearest {
		t.Fatalf("start: %d %s", w.Code, w.Body.String())
	}
	runner.Wait()
}
