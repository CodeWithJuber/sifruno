package servers

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// The changes this panel makes on another server, with the second token an
// admin saved for it (tokens.go). They are the calls the WHMCS module makes:
// read a website, suspend or resume it, make a WordPress website, and read the
// job that makes one. Each is a fixed request with checked values. Nothing
// here deletes a website, although the token could.

// How long each request may take, as the other panel needs them: it gives a
// website's change 11 minutes, and a new website's job one to start.
const (
	ReadWait   = 30 * time.Second
	CreateWait = 90 * time.Second
	StateWait  = 11*time.Minute + 15*time.Second
)

const (
	maxSiteBytes  = 1 << 20
	maxSitesBytes = 8 << 20
)

// Refusal is why a request did not do what was asked. Unknown says that the
// change was sent and its end was not heard of: it may have been done, and is
// never sent again. Otherwise nothing changed on that server.
type Refusal struct {
	ServerProblem
	Unknown bool
	// Missing: that server has no such website or job.
	Missing bool
	// Later: what answered a read is in front of that server's panel, such as
	// a web server while the panel restarts. Asking again soon may work.
	Later bool
	// Field is the value that server refused, by its name in the request.
	Field string
}

func notDone(p *ServerProblem) *Refusal { return &Refusal{ServerProblem: *manageWords(p)} }

// manageWords puts the second token's words in place of the Look only
// token's. These are read in a dialog, not on that server's own card, so it is
// "that server".
func manageWords(p *ServerProblem) *ServerProblem {
	if rest, ok := strings.CutPrefix(p.What, "This server"); ok {
		p.What = "That server" + rest
	}
	switch p.Kind {
	case "token":
		p.Why = "It was revoked, has expired, or is not one of that server's tokens."
		p.Next = "Create a new token with Websites only access on that server, and save it here with Manage websites there."
	case "access", "old":
		p.What, p.Why = "That server does not let this token do it", "The token's access there is not Websites only, or that server runs an older Sifruno."
		p.Next = "On that server, create a token with Websites only access, and save it here with Manage websites there."
	case "busy":
		p.Next = "Wait a few minutes, then try again."
	}
	return p
}

// Site is a website of another server, as it is there now.
type Site struct {
	ID       string
	Domain   string
	State    string
	Revision uint64
	// Reason is the one given when it was suspended, or "".
	Reason string
}

// NewWordPress is a WordPress website to make. Password goes into the one
// request and is kept nowhere here.
type NewWordPress struct {
	Domain, Title, AdminUser, AdminEmail, Password, PHPVersion string
}

// Job is the making of a website there.
type Job struct {
	ID     string
	Domain string
	// State is running, succeeded or failed.
	State string
	Steps []JobStep
	// Failure is set when it failed.
	Failure *JobFailure
	// Made is the finished website's ID there, and HTTPS whether it has a
	// certificate.
	Made  string
	HTTPS bool
}

// JobStep is one step. State is pending, running, done,
// skipped, failed or undone.
type JobStep struct{ Title, State, Message string }

// JobFailure is what the other server says of a failed job.
type JobFailure struct{ What, Why, Next, Technical string }

// asking is what a request would do there.
type asking int

const (
	// reading changes nothing.
	reading asking = iota
	// changing changes a website before it is answered, so an error answer may
	// come after the change.
	changing
	// starting starts a job. A panel answers 503 to it only when no job was
	// started: each such answer comes before the job does.
	starting
)

// answered is the refusal in an answer that is not what was asked for.
func answered(got answer, err error, status string, wait time.Duration, ask asking) *Refusal {
	code := problemCode(got.body)
	technical := status + " answered " + strconv.Itoa(got.status)
	if codeForm.MatchString(code) {
		technical += " " + code
	}
	said := quote(problemDetail(got.body))
	its := err == nil && panelFailure(got)
	switch {
	case got.status >= 300 && got.status < 400:
		return notDone(problem("redirect", technical))
	case got.status == http.StatusUnauthorized:
		return notDone(problem("token", technical))
	case got.status == http.StatusForbidden:
		return notDone(problem("access", technical))
	case got.status == http.StatusTooManyRequests:
		return notDone(problem("busy", technical))
	case got.status == http.StatusNotFound:
		return &Refusal{Missing: true, ServerProblem: ServerProblem{Kind: "missing", What: "That server does not have it", Why: "It was deleted there, or never made.", Next: "Reload the page.", Technical: technical}}
	case ask == starting && its && got.status == http.StatusServiceUnavailable:
		return &Refusal{ServerProblem: ServerProblem{Kind: "refused", What: "That server did not start it", Why: itSaid(said), Technical: technical}}
	case got.status == http.StatusRequestTimeout || got.status >= 500 || got.status < 300:
		if ask != reading {
			// The panel there answers 503 to a change also when it cannot
			// tell, and a web server in front of it answers for a panel that
			// still works.
			why := "That server got the request, and its answer does not say."
			if its {
				why = "That server got the request. " + itSaid(said)
			}
			return unknown(why, technical)
		}
		if its {
			return notDone(failure(said, technical))
		}
		if err != nil {
			return notDone(connectionProblem(err, wait))
		}
		r := notDone(problem("answer", technical))
		if got.status == http.StatusBadGateway || got.status == http.StatusServiceUnavailable || got.status == http.StatusGatewayTimeout {
			r.Later = true
			r.Why, r.Next = "Something in front of its panel answered instead: the panel is off, slow or starting again.", "If it goes on, check that the panel runs on that server."
		}
		return r
	}
	p := ServerProblem{Kind: "refused", What: "That server refused it", Why: itSaid(said), Technical: technical}
	if said == "" {
		p.Next = "Open that server's panel to see the website there."
	}
	return &Refusal{ServerProblem: p, Field: problemField(got.body)}
}

// itSaid quotes that server; said is bounded already.
func itSaid(said string) string {
	if said == "" {
		return "It gave no reason."
	}
	return "It said: “" + said + "”"
}

// failure is that server's own "it failed" to a read.
func failure(said, technical string) *ServerProblem {
	p := problem("failed", technical)
	p.Why = itSaid(said)
	return p
}

// panelFailure says whether an error answer is a panel's own, and not that of
// something in front of it: a panel names the status twice over.
func panelFailure(got answer) bool {
	var p struct {
		Title  string `json:"title"`
		Status int    `json:"status"`
		Detail string `json:"detail"`
	}
	return got.status >= 500 && json.Unmarshal(got.body, &p) == nil && p.Status == got.status && p.Title == http.StatusText(got.status) && p.Detail != ""
}

func unknown(why, technical string) *Refusal {
	return &Refusal{Unknown: true, ServerProblem: ServerProblem{Kind: "unknown", What: "It is not known whether it was done",
		Why: why, Next: "Look at the website there before you try again.", Technical: technical}}
}

// lost is the refusal for a request that got no answer.
func lost(err error, reached bool, status string, wait time.Duration, ask asking) *Refusal {
	p := connectionProblem(err, wait)
	if ask != reading && reached {
		return unknown("That server got the request, and its answer did not arrive.", status+": "+p.Technical)
	}
	return notDone(p)
}

var codeForm = regexp.MustCompile(`^[a-z_]{1,40}$`)

// problemDetail is the sentence in a panel's refusal.
func problemDetail(body []byte) string {
	var p struct {
		Detail string `json:"detail"`
	}
	_ = json.Unmarshal(body, &p)
	return p.Detail
}

// problemField is the field a panel's refusal names.
func problemField(body []byte) string {
	var p struct {
		Errors []struct {
			Location string `json:"location"`
		} `json:"errors"`
	}
	_ = json.Unmarshal(body, &p)
	for _, e := range p.Errors {
		if name, ok := strings.CutPrefix(e.Location, "body."); ok && slices.Contains([]string{"domain", "title", "admin_user", "admin_email", "admin_password", "php_version"}, name) {
			return name
		}
	}
	return ""
}

// quote bounds another server's words: one line of text, at most 400
// letters, and nothing at all when a token is in it.
func quote(s string) string { return bounded(s, 400) }

// joiners are the two invisible characters that words are spelled with, in
// Persian, Urdu and Hindi for example. Every other one is dropped, those that
// turn the direction of text included.
const joiners = "\u200c\u200d"

func bounded(s string, most int) string {
	if !utf8.ValidString(s) {
		return ""
	}
	s = strings.Trim(strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return ' '
		}
		if !unicode.IsPrint(r) && !strings.ContainsRune(joiners, r) {
			return -1
		}
		return r
	}, s), " "+joiners)
	// Looked for last, so that nothing invisible hides a token.
	if strings.Contains(strings.ToLower(strings.NewReplacer("\u200c", "", "\u200d", "").Replace(s)), "sfr_") {
		return ""
	}
	if letters := []rune(s); len(letters) > most {
		s = strings.TrimSpace(string(letters[:most])) + "…"
	}
	return s
}

// ValidDomain says whether d is a domain as it is sent to another server.
func ValidDomain(d string) bool { return len(d) <= 253 && domainForm.MatchString(d) }

// wrong is a value this package does not send.
func wrong(what string) *Refusal {
	return notDone(problem("answer", "not sent: "+what+" failed the check"))
}

type siteAnswer struct {
	AccountID  string `json:"account_id"`
	Domain     string `json:"domain"`
	State      string `json:"state"`
	Revision   uint64 `json:"revision"`
	Suspension *struct {
		Reason string `json:"reason"`
	} `json:"suspension"`
	SuspensionWarning string `json:"suspension_warning"`
}

func (a siteAnswer) site() (*Site, bool) {
	if !idForm.MatchString(a.AccountID) || !ValidDomain(a.Domain) || !slices.Contains(states, a.State) {
		return nil, false
	}
	out := &Site{ID: a.AccountID, Domain: a.Domain, State: a.State, Revision: a.Revision}
	if a.Suspension != nil {
		out.Reason = bounded(a.Suspension.Reason, 200)
	}
	return out, true
}

const sitesPath = "/api/v1/websites/sites"

// ReadSite reads one website of that server as it is now.
func (c *Client) ReadSite(ctx context.Context, m Managed, id string) (*Site, *Refusal) {
	if !idForm.MatchString(id) {
		return nil, wrong("the website's ID")
	}
	const status = "GET " + sitesPath + "/{id}"
	got, reached, err := c.send(ctx, m.Address, m.Token, request{method: http.MethodGet, path: sitesPath + "/" + id, wait: ReadWait, most: maxSiteBytes})
	if got.status == 0 {
		return nil, lost(err, reached, status, ReadWait, reading)
	}
	var in siteAnswer
	if got.status == http.StatusOK && err == nil && json.Unmarshal(got.body, &in) == nil {
		if site, ok := in.site(); ok && site.ID == id {
			return site, nil
		}
	}
	return nil, answered(got, err, status, ReadWait, reading)
}

// FindSite reads the website of that server whose main domain is domain, or
// nil when it has none.
func (c *Client) FindSite(ctx context.Context, m Managed, domain string) (*Site, *Refusal) {
	if !ValidDomain(domain) {
		return nil, wrong("the domain")
	}
	const status = "GET " + sitesPath
	got, reached, err := c.send(ctx, m.Address, m.Token, request{method: http.MethodGet, path: sitesPath, wait: ReadWait, most: maxSitesBytes})
	if got.status == 0 {
		return nil, lost(err, reached, status, ReadWait, reading)
	}
	var in struct {
		Sites []siteAnswer `json:"sites"`
	}
	if got.status != http.StatusOK || err != nil || json.Unmarshal(got.body, &in) != nil || in.Sites == nil {
		return nil, answered(got, err, status, ReadWait, reading)
	}
	for _, v := range in.Sites {
		if v.Domain == domain {
			if site, ok := v.site(); ok {
				return site, nil
			}
		}
	}
	return nil, nil
}

// SetSiteState suspends a website there, with a reason or "", or resumes it.
// revision is the website's as ReadSite answered it, so a change made there
// meanwhile, this one included, is not made over. warning is what that server
// says is still to do.
func (c *Client) SetSiteState(ctx context.Context, m Managed, id, state, reason string, revision uint64) (site *Site, warning string, refused *Refusal) {
	if !idForm.MatchString(id) || state != "active" && state != "suspended" || revision == 0 {
		return nil, "", wrong("the change")
	}
	// A panel that cannot keep a reason refuses even an empty one.
	body := map[string]any{"state": state, "expected_revision": revision}
	if state == "suspended" && reason != "" {
		body["reason"] = reason
	}
	sent, err := json.Marshal(body)
	if err != nil {
		return nil, "", wrong("the change")
	}
	const status = "POST " + sitesPath + "/{id}/state"
	got, reached, err := c.send(ctx, m.Address, m.Token, request{method: http.MethodPost, path: sitesPath + "/" + id + "/state", body: sent, wait: StateWait, most: maxSiteBytes})
	if got.status == 0 {
		return nil, "", lost(err, reached, status, StateWait, changing)
	}
	var in siteAnswer
	if got.status == http.StatusOK && err == nil && json.Unmarshal(got.body, &in) == nil {
		if site, ok := in.site(); ok && site.ID == id && site.State == state {
			return site, quote(in.SuspensionWarning), nil
		}
	}
	return nil, "", answered(got, err, status, StateWait, changing)
}

// CreateWordPress asks that server to make a WordPress website and returns the
// job that does. That server makes one website at a time and refuses a domain
// it has or is making, so asking twice does not make two.
func (c *Client) CreateWordPress(ctx context.Context, m Managed, w NewWordPress) (*Job, *Refusal) {
	if !ValidDomain(w.Domain) {
		return nil, wrong("the domain")
	}
	sent, err := json.Marshal(map[string]string{"domain": w.Domain, "title": w.Title, "admin_user": w.AdminUser, "admin_email": w.AdminEmail, "admin_password": w.Password, "php_version": w.PHPVersion})
	if err != nil {
		return nil, wrong("the website")
	}
	const path = "/api/v1/websites/wordpress"
	got, reached, err := c.send(ctx, m.Address, m.Token, request{method: http.MethodPost, path: path, body: sent, wait: CreateWait, most: maxSiteBytes})
	if got.status == 0 {
		return nil, lost(err, reached, "POST "+path, CreateWait, starting)
	}
	if got.status == http.StatusAccepted && err == nil {
		if job, ok := readJob(got.body); ok && job.Domain == w.Domain {
			return job, nil
		}
	}
	return nil, answered(got, err, "POST "+path, CreateWait, starting)
}

// ReadJob reads how far the making of a website is.
func (c *Client) ReadJob(ctx context.Context, m Managed, id string) (*Job, *Refusal) {
	if !idForm.MatchString(id) {
		return nil, wrong("the job's ID")
	}
	const path, status = "/api/v1/websites/jobs/", "GET /api/v1/websites/jobs/{id}"
	got, reached, err := c.send(ctx, m.Address, m.Token, request{method: http.MethodGet, path: path + id, wait: ReadWait, most: maxSiteBytes})
	if got.status == 0 {
		return nil, lost(err, reached, status, ReadWait, reading)
	}
	if got.status == http.StatusOK && err == nil {
		if job, ok := readJob(got.body); ok && job.ID == id {
			return job, nil
		}
	}
	return nil, answered(got, err, status, ReadWait, reading)
}

// readJob checks and bounds a job's words.
func readJob(body []byte) (*Job, bool) {
	var in struct {
		Job struct {
			ID     string `json:"id"`
			Domain string `json:"domain"`
			State  string `json:"state"`
			Steps  []struct {
				Title   string `json:"title"`
				State   string `json:"state"`
				Message string `json:"message"`
			} `json:"steps"`
			Error *struct {
				What      string `json:"what"`
				Why       string `json:"why"`
				Next      string `json:"next"`
				Technical string `json:"technical"`
			} `json:"error"`
			Result *struct {
				URL       string `json:"url"`
				AccountID string `json:"account_id"`
			} `json:"result"`
		} `json:"job"`
	}
	if json.Unmarshal(body, &in) != nil {
		return nil, false
	}
	j := in.Job
	if !idForm.MatchString(j.ID) || !ValidDomain(j.Domain) || !slices.Contains([]string{"running", "succeeded", "failed"}, j.State) {
		return nil, false
	}
	out := &Job{ID: j.ID, Domain: j.Domain, State: j.State, Steps: []JobStep{}}
	for _, step := range j.Steps[:min(len(j.Steps), 20)] {
		if !slices.Contains([]string{"pending", "running", "done", "skipped", "failed", "undone"}, step.State) {
			step.State = "pending"
		}
		out.Steps = append(out.Steps, JobStep{Title: bounded(step.Title, 80), State: step.State, Message: bounded(step.Message, 400)})
	}
	if j.State == "failed" {
		out.Failure = &JobFailure{What: "The website was not made"}
		if e := j.Error; e != nil {
			out.Failure.Why, out.Failure.Next, out.Failure.Technical = quote(e.Why), quote(e.Next), bounded(e.Technical, 1000)
			if what := quote(e.What); what != "" {
				out.Failure.What = what
			}
		}
	}
	if r := j.Result; j.State == "succeeded" && r != nil {
		if idForm.MatchString(r.AccountID) {
			out.Made = r.AccountID
		}
		if u, err := url.Parse(r.URL); err == nil {
			out.HTTPS = u.Scheme == "https"
		}
	}
	return out, true
}
