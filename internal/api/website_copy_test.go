package api

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"sifruno/internal/hostaccounts"
	"sifruno/internal/olsweb"
	"sifruno/internal/wizard"
)

func (b *heldBroker) PHPSettings(_ context.Context, id string) (hostaccounts.PHPSettingsView, error) {
	return hostaccounts.PHPSettingsView{AccountID: id, MemoryMiB: 1024, Moved: []olsweb.PHPSetting{}, Panel: []olsweb.PHPSetting{}}, nil
}

func (b *heldBroker) CheckWordPressCopy(context.Context, string, hostaccounts.WordPressCopyCheckInput, string) (hostaccounts.WordPressCopyCheck, error) {
	return hostaccounts.WordPressCopyCheck{Version: "7.1.5", FilesBytes: 60 << 20, DatabaseBytes: 1 << 20, NeedBytes: 70 << 20}, nil
}

func (b *heldBroker) CopyWordPress(_ context.Context, _ string, in hostaccounts.WordPressCopyInput, _ string) (hostaccounts.WordPressCopyResult, error) {
	b.wait()
	return hostaccounts.WordPressCopyResult{Revision: in.ExpectedRevision, Version: "7.1.5", Replaced: []hostaccounts.WordPressCopyAddress{}}, nil
}

// site is the website as the login's list has it.
func (r *resellerRig) site(t *testing.T, as login, domain string) (Website, bool) {
	t.Helper()
	w := r.get(as, "/api/v1/websites/sites")
	var list struct {
		Sites []Website `json:"sites"`
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &list) != nil {
		t.Fatalf("websites: %d %s", w.Code, w.Body)
	}
	i := slices.IndexFunc(list.Sites, func(s Website) bool { return s.Domain == domain })
	if i < 0 {
		return Website{}, false
	}
	// Its own page says the same.
	w = r.get(as, "/api/v1/websites/sites/"+list.Sites[i].AccountID)
	var page Website
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &page) != nil {
		t.Fatalf("%s: %d %s", domain, w.Code, w.Body)
	}
	if links(page) != links(list.Sites[i]) {
		t.Errorf("%s: its page says %s, the list %s", domain, links(page), links(list.Sites[i]))
	}
	return list.Sites[i], true
}

func links(s Website) string {
	raw, _ := json.Marshal([]any{s.CopyOf, s.Copies})
	return string(raw)
}

func (r *resellerRig) copies(as login, id string, revision uint64, domain string) *httptest.ResponseRecorder {
	return r.post(as, "/api/v1/websites/sites/"+id+"/copy", map[string]any{"domain": domain, "expected_revision": revision})
}

func TestAnAdminMakesATestCopy(t *testing.T) {
	r := newResellerRig(t, 3)
	source, _ := r.site(t, r.admin, "agency.example")
	if links(source) != "[null,null]" {
		t.Fatalf("before: %s", links(source))
	}
	for name, tc := range map[string]struct {
		w    *httptest.ResponseRecorder
		code int
		says string
	}{
		"an old revision":     {r.copies(r.admin, r.first, source.Revision+1, "test.agency.example"), 409, "changed after the page loaded"},
		"no revision":         {r.copies(r.admin, r.first, 0, "test.agency.example"), 422, "expected_revision"},
		"no domain":           {r.copies(r.admin, r.first, source.Revision, ""), 422, "domain name"},
		"its own domain":      {r.copies(r.admin, r.first, source.Revision, "www.agency.example"), 409, "one address"},
		"a domain in use":     {r.copies(r.admin, r.first, source.Revision, "shop.rival.example"), 409, "shop.rival.example"},
		"the panel's address": {r.copies(r.admin, r.first, source.Revision, "panel.host.example"), 422, "panel"},
		"no such website":     {r.copies(r.admin, strings.Repeat("e", 32), 1, "test.agency.example"), 404, "not found"},
		"a field too many":    {r.post(r.admin, "/api/v1/websites/sites/"+r.first+"/copy", map[string]any{"domain": "test.agency.example", "expected_revision": source.Revision, "title": "Mine"}), 422, "Send only domain and expected_revision"},
	} {
		if _, detail := refusal(t, tc.w); tc.w.Code != tc.code || !strings.Contains(detail, tc.says) {
			t.Errorf("%s: %d %s", name, tc.w.Code, tc.w.Body)
		}
	}

	job := startedJob(t, r.copies(r.admin, r.first, source.Revision, "test.agency.example"))
	wantEntry(t, activityFixture{siteFixture: r.siteFixture, store: r.activity}.newest(t), "local-operator", false, "copy-website", map[string]string{"account_id": r.first, "domain": "agency.example", "copy_domain": "test.agency.example"}, 202)
	r.runner.Wait()
	if job = r.job(t, r.admin, job.ID); job.State != wizard.StateSucceeded || job.CopyOf == nil || job.CopyOf.Domain != "agency.example" {
		t.Fatalf("the job: %+v %+v", job, job.Error)
	}
	// Whoever has the website has the copy, and both say what they are.
	for name, as := range map[string]login{"the admin": r.admin, "the reseller": r.agency, "its customer": r.bakery} {
		copied, ok := r.site(t, as, "test.agency.example")
		if !ok || links(copied) != `[{"account_id":"`+r.first+`","domain":"agency.example","deleted":false},null]` {
			t.Fatalf("%s reads of the copy: %v %s", name, ok, links(copied))
		}
		if source, _ = r.site(t, as, "agency.example"); links(source) != `[null,[{"account_id":"`+copied.AccountID+`","domain":"test.agency.example"}]]` {
			t.Fatalf("%s reads of the website: %s", name, links(source))
		}
	}
	if got := r.domains(t, r.rival); !slices.Equal(got, []string{"shop.rival.example"}) {
		t.Fatalf("another has %v", got)
	}

	// Who has one of the two learns nothing of the other's name.
	copied, _ := r.site(t, r.admin, "test.agency.example")
	if w := r.post(r.admin, "/api/v1/session/customers/rival/websites", map[string]any{"websites": []string{r.others, copied.AccountID}}); w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if theirs, _ := r.site(t, r.rival, "test.agency.example"); links(theirs) != `[{"account_id":"","domain":"","deleted":false},null]` {
		t.Fatalf("another reads %s", links(theirs))
	}
	if w := r.post(r.admin, "/api/v1/session/customers/rival/websites", map[string]any{"websites": []string{r.others, r.first}}); w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if theirs, _ := r.site(t, r.rival, "agency.example"); links(theirs) != "[null,null]" {
		t.Fatalf("another reads %s", links(theirs))
	}

	// The website is deleted: the copy stays, and says to an admin what it was.
	source, _ = r.site(t, r.admin, "agency.example")
	if w := r.post(r.admin, "/api/v1/websites/sites/"+r.first+"/delete", map[string]any{"confirm_domain": "agency.example", "expected_revision": source.Revision}); w.Code != 200 {
		t.Fatalf("delete: %d %s", w.Code, w.Body)
	}
	if left, _ := r.site(t, r.admin, "test.agency.example"); links(left) != `[{"account_id":"`+r.first+`","domain":"agency.example","deleted":true},null]` {
		t.Fatalf("the admin reads %s", links(left))
	}
	if left, _ := r.site(t, r.agency, "test.agency.example"); links(left) != `[{"account_id":"","domain":"","deleted":false},null]` {
		t.Fatalf("the reseller reads %s", links(left))
	}
}

// What holds for a reseller's new website holds for its copy: its number, its
// plans, and the names it may use. And the website is its own.
func TestAResellerMakesATestCopy(t *testing.T) {
	r := newResellerRig(t, 2)
	source, _ := r.site(t, r.agency, "agency.example")
	w := r.copies(r.agency, r.first, source.Revision, "test.agency.example")
	if _, detail := refusal(t, w); w.Code != 409 || detail != websiteCopyPlan {
		t.Fatalf("a website on no plan of its own: %d %s", w.Code, w.Body)
	}
	onPlan := func(name string) {
		r.broker.change(r.first, func(a *hostaccounts.Account) { a.Plan = name })
	}
	onPlan("Big")
	if w = r.copies(r.agency, r.first, source.Revision, "test.agency.example"); w.Code != 409 {
		t.Fatalf("a website on a plan that is not its own: %d %s", w.Code, w.Body)
	}
	onPlan("Small")

	rivals, _ := r.site(t, r.admin, "shop.rival.example")
	theirs, none := r.copies(r.agency, r.others, rivals.Revision, "test.agency.example"), r.copies(r.agency, strings.Repeat("e", 32), 1, "test.agency.example")
	if theirs.Code != 404 || theirs.Body.String() != none.Body.String() {
		t.Fatalf("another's website: %d %s, none: %s", theirs.Code, theirs.Body, none.Body)
	}
	for _, domain := range []string{"rival.example", "test.shop.rival.example", "host.example"} {
		if w = r.copies(r.agency, r.first, source.Revision, domain); w.Code != 409 {
			t.Errorf("a copy at %s: %d %s", domain, w.Code, w.Body)
		}
	}
	// Its customer has the website and makes none.
	if w = r.copies(r.bakery, r.first, source.Revision, "test.agency.example"); w.Code != 403 || problem(w) != "customer_not_allowed" {
		t.Fatalf("its customer: %d %s", w.Code, w.Body)
	}

	job := startedJob(t, r.copies(r.agency, r.first, source.Revision, "test.agency.example"))
	r.runner.Wait()
	if job = r.job(t, r.agency, job.ID); job.State != wizard.StateSucceeded || job.For.Given != wizard.GivenCustomer {
		t.Fatalf("the job: %+v %+v %+v", job, job.Error, job.For)
	}
	for name, as := range map[string]login{"the reseller": r.agency, "its customer": r.bakery} {
		if got := r.domains(t, as); !slices.Equal(got, []string{"agency.example", "test.agency.example"}) {
			t.Errorf("%s has %v", name, got)
		}
	}
	accounts, _ := r.broker.List(context.Background())
	if a := accounts[len(accounts)-1]; a.Domain != "test.agency.example" || a.Plan != "Small" || a.Limits.MemoryMiB != 1024 {
		t.Errorf("its plan: %+v", a)
	}
	// That was its second, as many as an admin allowed.
	w = r.copies(r.agency, r.first, source.Revision, "test2.agency.example")
	if _, detail := refusal(t, w); w.Code != 409 || !strings.Contains(detail, "You have 2 websites, and your host lets you have 2 in all") {
		t.Fatalf("one more: %d %s", w.Code, w.Body)
	}
}

func TestOnlyWordPressHasATestCopy(t *testing.T) {
	r := newResellerRig(t, 3)
	r.made(t, r.agency, r.php("plain.example"))
	site, _ := r.site(t, r.admin, "plain.example")
	w := r.copies(r.admin, site.AccountID, site.Revision, "test.plain.example")
	if _, detail := refusal(t, w); w.Code != 409 || detail != websiteCopyKind {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
}
