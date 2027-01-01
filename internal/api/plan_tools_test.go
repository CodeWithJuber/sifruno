package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"

	"sifruno/internal/hostaccounts"
	"sifruno/internal/plans"
)

// Every route a customer may use about a website is either one of the plan's
// tools or named as open to every plan; adding one without deciding fails
// here (and planAdmits refuses it).
func TestEveryCustomerRouteHasAPlanTool(t *testing.T) {
	used := map[string]bool{}
	for pattern, access := range customerRoutes {
		tool, ok := planTools[pattern]
		if ok != (access == ownWebsite) {
			t.Errorf("%q: planTools (plan_tools.go) must name every ownWebsite route and no other: decide which tool of a plan it belongs to, or \"\" for none", pattern)
		}
		if tool != "" && !slices.Contains(plans.Tools, tool) {
			t.Errorf("%q: %q is no tool", pattern, tool)
		}
		used[tool] = true
	}
	for pattern := range planTools {
		if _, ok := customerRoutes[pattern]; !ok {
			t.Errorf("planTools names %q, which is not in customerRoutes", pattern)
		}
	}
	for _, tool := range plans.Tools {
		if !used[tool] {
			t.Errorf("no route belongs to the tool %q, so taking it off does nothing", tool)
		}
	}
}

// planToolsCustomer is a website on a plan without cron and email, one on a
// plan with everything and one on no plan, with the customer of all three.
type planToolsCustomer struct {
	plansTest
	customer          *http.Cookie
	csrfOfCustomer    string
	less, all, noPlan string // websites
	lessPlan          string
}

func newPlanToolsCustomer(t *testing.T) planToolsCustomer {
	t.Helper()
	p := newPlansTest(t)
	c := planToolsCustomer{plansTest: p, less: p.site(t, "less.example"), all: p.site(t, "all.example"), noPlan: p.site(t, "none.example")}
	c.lessPlan = p.plan(t, "Small", 1024, 1024)
	full := p.plan(t, "Full", 1024, 1024)
	for id, plan := range map[string]string{c.less: c.lessPlan, c.all: full} {
		if w := p.put(t, id, plan); w.Code != 200 {
			t.Fatalf("put on the plan: %d %s", w.Code, w.Body)
		}
	}
	c.without(t, "logs", "email", "cron")
	c.customer, c.csrfOfCustomer = customerSession(t, p.siteFixture, p.cookie, p.csrf, "alice", loopback(p.siteFixture), c.less, c.all, c.noPlan)
	return c
}

// without saves the small plan with these tools taken off.
func (c planToolsCustomer) without(t *testing.T, tools ...string) {
	t.Helper()
	body := planBody("Small", 1024, 1024, c.list(t).Revision)
	body["tools_off"] = append([]string{}, tools...)
	if w := c.post(plansPath+"/"+c.lessPlan, body); w.Code != 200 {
		t.Fatalf("save the plan: %d %s", w.Code, w.Body)
	}
}

func (c planToolsCustomer) ask(method, path string, body any) (int, string) {
	w := websiteRequest(c.handler, method, path, body, c.customer, c.csrfOfCustomer)
	return w.Code, w.Body.String()
}

func planRefused(code int, body string) bool {
	return code == 403 && strings.Contains(body, `"not_in_plan"`)
}

func TestPlanKeepsItsToolsFromCustomers(t *testing.T) {
	c := newPlanToolsCustomer(t)
	for pattern, tool := range planTools {
		method, path, _ := strings.Cut(pattern, " ")
		for id, off := range map[string]bool{c.less: slices.Contains([]string{"cron", "email", "logs"}, tool), c.all: false, c.noPlan: false} {
			at := strings.NewReplacer("{account_id}", id, "{kind}", "access", "{name}", "x", "{user}", "x").Replace(path)
			if code, body := c.ask(method, at, map[string]any{}); planRefused(code, body) != off {
				t.Errorf("%s %s: refused for the plan %t, want %t: %d %s", method, at, !off, off, code, body)
			}
		}
	}
	// An admin is not held to the plan, and the customer is, also when the
	// admin looks at the panel as that customer.
	cron := "/api/v1/websites/sites/" + c.less + "/cron"
	if w := websiteRequest(c.handler, "GET", cron, nil, c.cookie, ""); w.Code == 403 {
		t.Errorf("admin: %d %s", w.Code, w.Body)
	}
	if w := c.post("/api/v1/session/view-as", map[string]string{"username": "alice"}); w.Code != 200 {
		t.Fatalf("view as: %d %s", w.Code, w.Body)
	}
	if w := websiteRequest(c.handler, "GET", cron, nil, c.cookie, ""); !planRefused(w.Code, w.Body.String()) {
		t.Errorf("viewing as the customer: %d %s", w.Code, w.Body)
	}
	if w := c.post("/api/v1/session/view-as/end", map[string]string{}); w.Code >= 300 {
		t.Fatalf("end view: %d %s", w.Code, w.Body)
	}
	// What the admin changes counts from the next request on.
	if code, body := c.ask("GET", cron, nil); !planRefused(code, body) {
		t.Fatalf("before the change: %d %s", code, body)
	}
	c.without(t)
	if code, body := c.ask("GET", cron, nil); planRefused(code, body) {
		t.Errorf("after the plan has every tool again: %d %s", code, body)
	}
	c.without(t, "cron")
	if w := c.put(t, c.less, ""); w.Code != 200 {
		t.Fatalf("take off the plan: %d %s", w.Code, w.Body)
	}
	if code, body := c.ask("GET", cron, nil); planRefused(code, body) {
		t.Errorf("after the website left the plan: %d %s", code, body)
	}
}

// When the panel cannot tell what a plan has, a tool it may be without stays
// closed, and the website itself can still be read.
func TestPlanToolsThatCannotBeChecked(t *testing.T) {
	c := newPlanToolsCustomer(t)
	site := func(id, rest string) string { return "/api/v1/websites/sites/" + id + rest }
	unknown := func(code int, body string) bool {
		return code == 503 && strings.Contains(body, `"plan_unknown"`)
	}
	c.broker.listErr = errors.New("the broker is away")
	if code, body := c.ask("GET", site(c.less, "/cron"), nil); !unknown(code, body) {
		t.Errorf("no accounts: %d %s", code, body)
	}
	c.broker.listErr = nil
	if err := os.WriteFile(c.store.Path(), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{c.less, c.all} {
		if code, body := c.ask("GET", site(id, "/cron"), nil); !unknown(code, body) {
			t.Errorf("damaged plans, on a plan: %d %s", code, body)
		}
		if code, body := c.ask("GET", site(id, ""), nil); code != 200 {
			t.Errorf("damaged plans, the website: %d %s", code, body)
		}
	}
	if code, body := c.ask("GET", site(c.noPlan, "/cron"), nil); unknown(code, body) || planRefused(code, body) {
		t.Errorf("damaged plans, on no plan: %d %s", code, body)
	}
}

func TestPlanToolsInTheAnswers(t *testing.T) {
	c := newPlanToolsCustomer(t)
	want := []string{"email", "cron", "logs"}
	for _, e := range c.list(t).Plans {
		if off := e.ID == c.lessPlan; e.ToolsOff == nil || off && !slices.Equal(e.ToolsOff, want) || !off && len(e.ToolsOff) != 0 {
			t.Errorf("%s: %#v", e.Name, e.ToolsOff)
		}
	}
	read := func(cookie *http.Cookie, id string) WebsitePlan {
		t.Helper()
		var site Website
		w := websiteRequest(c.handler, "GET", "/api/v1/websites/sites/"+id, nil, cookie, "")
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &site) != nil || site.Plan == nil {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
		return *site.Plan
	}
	for name, cookie := range map[string]*http.Cookie{"admin": c.cookie, "customer": c.customer} {
		if got := read(cookie, c.less); !slices.Equal(got.ToolsOff, want) {
			t.Errorf("%s: %+v", name, got)
		}
		if got := read(cookie, c.all); got.ToolsOff != nil {
			t.Errorf("%s, a full plan: %+v", name, got)
		}
	}
	if got := read(c.customer, c.less); got.ID != "" || got.Standing != "" || got.FormerNames != nil {
		t.Errorf("the customer is told more than the name and the tools: %+v", got)
	}
	// A caller that leaves tools_off out keeps what the plan has.
	if w := c.post(plansPath+"/"+c.lessPlan, planBody("Small", 2048, 1024, c.list(t).Revision)); w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if got := read(c.cookie, c.less); !slices.Equal(got.ToolsOff, want) {
		t.Errorf("after a save without tools_off: %+v", got)
	}
	// Not a tool, or not a list: nothing is saved.
	before := c.list(t)
	for _, bad := range []any{[]string{"terminal"}, []string{"cron", ""}, "cron", []any{1}, nil} {
		body := planBody("Small", 2048, 1024, before.Revision)
		body["tools_off"] = bad
		if w := c.post(plansPath+"/"+c.lessPlan, body); w.Code != 422 {
			t.Errorf("%v: %d %s", bad, w.Code, w.Body)
		}
	}
	if after := c.list(t); after.Revision != before.Revision {
		t.Errorf("a refused save changed the plans: %d, %d", before.Revision, after.Revision)
	}
}

// A server whose plans take nothing away asks the broker nothing more for a
// customer's request.
func TestPlansWithEveryToolReadNoAccounts(t *testing.T) {
	c := newPlanToolsCustomer(t)
	c.without(t)
	o, before := Options{Plans: c.store, Accounts: c.broker}, 0
	reads := func() int {
		n := c.broker.lists - before
		before = c.broker.lists
		return n
	}
	reads()
	if without, err := planWithout(t.Context(), o, c.less, "cron"); without || err != nil || reads() != 0 {
		t.Fatalf("every tool is there: %t %v", without, err)
	}
	c.without(t, "logs")
	reads()
	if without, err := planWithout(t.Context(), o, c.less, "cron"); without || err != nil || reads() != 0 {
		t.Fatalf("another tool is off: %t %v", without, err)
	}
	if without, err := planWithout(t.Context(), o, c.less, "logs"); !without || err != nil || reads() != 1 {
		t.Fatalf("off: %t %v", without, err)
	}
	c.broker.change(c.less, func(a *hostaccounts.Account) { a.Plan = "Its own" })
	if without, err := planWithout(t.Context(), o, c.less, "logs"); without || err != nil {
		t.Fatalf("a plan this panel does not have: %t %v", without, err)
	}
}

// A malware scan and its report go with the Protection page's tool; moving,
// keeping and putting back a file also need Files.
func TestMalwareFollowsTheProtectionAndFilesTools(t *testing.T) {
	c := newPlanToolsCustomer(t)
	site := func(action string) string { return "/api/v1/websites/sites/" + c.less + "/" + action }
	routes := map[string]string{"malware": "GET", "malware-scan": "POST", "malware-quarantine": "POST", "malware-keep": "POST", "malware-put-back": "POST"}
	files := map[string]bool{"malware-quarantine": true, "malware-keep": true, "malware-put-back": true}
	for _, off := range [][]string{{plans.ToolFiles}, {plans.ToolDomains}, {}} {
		c.without(t, off...)
		for action, method := range routes {
			want := slices.Contains(off, plans.ToolDomains) || files[action] && slices.Contains(off, plans.ToolFiles)
			if code, body := c.ask(method, site(action), map[string]any{}); planRefused(code, body) != want {
				t.Errorf("without %v, %s: refused %t, want %t: %d %s", off, action, !want, want, code, body)
			}
		}
	}
	for pattern, tools := range planAlsoTools {
		if _, ok := planTools[pattern]; !ok {
			t.Errorf("%s needs more tools but has no planTools entry", pattern)
		}
		for _, tool := range tools {
			if !slices.Contains(plans.Tools, tool) {
				t.Errorf("%s: %q is no tool", pattern, tool)
			}
		}
	}
}
