package api

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"sifruno/internal/hostaccounts"
	"sifruno/internal/wizard"
)

func (b *heldBroker) InstallApp(context.Context, string, hostaccounts.AppInput, string) (hostaccounts.AppResult, error) {
	return hostaccounts.AppResult{Version: "1"}, nil
}

func (b *heldBroker) SetPHPSettings(ctx context.Context, id string, _ hostaccounts.PHPSettingsInput, _ string) (hostaccounts.Account, error) {
	accounts, err := b.List(ctx)
	for _, a := range accounts {
		if a.ID == id {
			return a, nil
		}
	}
	return hostaccounts.Account{}, err
}

func appBody(app, domain string, change ...any) map[string]any {
	body := map[string]any{"app": app, "domain": domain, "title": "", "admin_user": "siteadmin", "admin_email": "me@example.com", "admin_password": wizardPassword, "php_version": "8.3"}
	if app == hostaccounts.AppJoomla {
		body["title"] = "My site"
	}
	for i := 0; i+1 < len(change); i += 2 {
		body[change[i].(string)] = change[i+1]
	}
	return body
}

// The list's names are what the page reads, and who may see it and ask for
// an app website is who may make any other.
func TestAppWebsiteRoutes(t *testing.T) {
	r := newResellerRig(t, 5)
	w := r.get(r.admin, appSitesPath)
	var list struct {
		Apps []map[string]any `json:"apps"`
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &list) != nil || len(list.Apps) != len(hostaccounts.Apps()) {
		t.Fatalf("the list: %d %s", w.Code, w.Body)
	}
	for _, app := range list.Apps {
		for _, key := range []string{"id", "name", "maker", "about", "version", "php_versions", "min_disk_mib", "min_memory_mib", "admin_user_min", "admin_user_max", "site_name"} {
			if _, ok := app[key]; !ok {
				t.Errorf("%v has no %s", app["id"], key)
			}
		}
		if len(app) != 11 {
			t.Errorf("%v holds more than the page reads: %v", app["id"], app)
		}
	}
	if w = r.get(r.agency, appSitesPath); w.Code != 200 {
		t.Errorf("a reseller that makes websites reads the list: %d", w.Code)
	}
	for name, who := range map[string]login{"a reseller's customer": r.bakery, "a customer": r.rival} {
		if w = r.get(who, appSitesPath); w.Code != 403 {
			t.Errorf("%s reads the list: %d", name, w.Code)
		}
		if w = r.post(who, appSitesPath, appBody(hostaccounts.AppJoomla, "new.example")); w.Code != 403 {
			t.Errorf("%s makes an app website: %d", name, w.Code)
		}
	}
	if w = websiteRequest(r.handler, "POST", appSitesPath, appBody(hostaccounts.AppJoomla, "new.example"), r.admin.cookie, ""); w.Code != 403 {
		t.Errorf("without the CSRF header: %d", w.Code)
	}
	for name, c := range map[string]struct {
		as     login
		field  string
		change []any
	}{
		"not listed":            {r.admin, "", []any{"app", "drupal"}},
		"a longer name":         {r.admin, "admin_user", []any{"admin_user", strings.Repeat("a", 31)}},
		"an older PHP":          {r.admin, "php_version", []any{"php_version", "8.1"}},
		"a reseller's own plan": {r.agency, "plan", nil},
	} {
		w = r.post(c.as, appSitesPath, appBody(hostaccounts.AppJoomla, "new.example", c.change...))
		if field, detail := refusal(t, w); w.Code != 422 || field != c.field && c.field != "" || strings.Contains(detail, wizardPassword) {
			t.Errorf("%s: %d %s %s", name, w.Code, field, detail)
		}
	}
}

// An app website says which app it runs, and is not put on a PHP version the
// app does not run on.
func TestAppWebsiteKeepsAPHPItsAppRunsOn(t *testing.T) {
	r := newResellerRig(t, 5)
	r.broker.jobs = map[string][]hostaccounts.CronJob{}
	job := startedJob(t, r.post(r.agency, appSitesPath, appBody(hostaccounts.AppNextcloud, "cloud.example", "plan", r.small)))
	r.runner.Wait()
	if job = r.job(t, r.agency, job.ID); job.State != wizard.StateSucceeded || job.App == nil || job.App.ID != hostaccounts.AppNextcloud {
		t.Fatalf("the job: %+v %+v", job, job.Error)
	}
	path := "/api/v1/websites/sites/" + job.Result.AccountID
	var site Website
	w := r.get(r.admin, path)
	if json.Unmarshal(w.Body.Bytes(), &site) != nil || site.Kind != wizard.KindApp || site.App == nil || site.App.Name != "Nextcloud" {
		t.Fatalf("the website: %d %s", w.Code, w.Body)
	}
	w = r.post(r.admin, path+"/php", map[string]any{"php_version": "8.2", "expected_revision": site.Revision})
	if w.Code != 422 || !strings.Contains(problemDetail(t, w), "Nextcloud needs PHP 8.3 or 8.4") {
		t.Errorf("PHP 8.2: %d %s", w.Code, w.Body)
	}
	if w = r.post(r.admin, path+"/php", map[string]any{"php_version": "8.4", "expected_revision": site.Revision}); w.Code == 422 {
		t.Errorf("PHP 8.4: %d %s", w.Code, w.Body)
	}
}
