// Package gitpreviews makes a preview of each pull request of a website that
// is deployed from Git, keeps it up to date with the pull request's branch,
// and takes it away when the pull request or its branch is gone, or after
// MaxAge without a new commit.
//
// Which pull requests there are comes from the Git host's refs alone
// (internal/sitefiles/git_preview.go): only those of the repository's own
// branches, never a fork's, and no API and no new secret is needed.
//
// A preview is a hosting account of its own, made with the same typed
// operations of the root broker as any website: its own Linux user, limits,
// PHP and web root, so its code reads nothing of the website it is for. It
// gets that website's PHP version and limits, no database, and none of its
// files; what it shows is the branch. The Git key stays with the website: its
// own user packs the branch, and the panel carries the archive over.
//
// Previews have an address without any DNS work: sslip.io answers a name that
// holds an IP address with that address. Each asks for a password from its
// first file on, which also keeps search engines out.
//
// The package is a loop that compares what should be there with the accounts
// on the server, one piece of work at a time. Every step can be done again, so
// a panel that stops in the middle goes on where it was.
package gitpreviews

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"

	"sifruno/internal/hostaccounts"
	"sifruno/internal/securestate"
	"sifruno/internal/sitefiles"
)

const (
	// Interval is how often a repository is looked at.
	Interval = 5 * time.Minute
	// maxInterval is how far the tries go apart while they fail.
	maxInterval = time.Hour
	// stuckInterval is the time between two tries of a commit that cannot be
	// shown as it is. Another commit is tried at once.
	stuckInterval = 24 * time.Hour
	// pause is how often the worker asks again when nothing was to do.
	pause = 5 * time.Second
	// workTime bounds one piece of work: a fetch, two transfers and an
	// unpacking, each with a limit of its own.
	workTime = 45 * time.Minute

	// MaxPerSite and MaxPerServer bound the previews there are at once.
	MaxPerSite   = 3
	MaxPerServer = 10
	// QuotaMiB is each preview's disk quota.
	QuotaMiB = 1024
	// MaxAge is how long a preview stays without a new commit. A pull request
	// that was closed while its branch stays looks like an open one, so
	// something has to end its preview.
	MaxAge = 14 * 24 * time.Hour
	// missesToRemove is how many looks in a row must miss a pull request. A Git
	// host updates a pull request a moment after its branch, and for that
	// moment the two do not match.
	missesToRemove = 2

	// User is the name that opens every preview.
	User = "preview"
	// Actor is who the account service is told.
	Actor = "automatic"
)

// The problems that are not the file helper's.
const (
	ProblemBusy      = "busy"       // the account service had other work, or the revision moved
	ProblemServer    = "server"     // it did not answer, or failed
	ProblemOldHelper = "old_helper" // it does not know the preview operations
	ProblemRejected  = "rejected"   // the web server refused the configuration, or PHP is missing
	ProblemNotSaved  = "not_saved"  // the panel could not write its list
)

// Why a preview is being taken away.
const (
	RemovingGone    = "gone"    // the pull request or its branch is gone
	RemovingAge     = "age"     // MaxAge without a new commit
	RemovingOff     = "off"     // previews were turned off, or the website's Git was disconnected
	RemovingSource  = "source"  // the website has another repository now
	RemovingWebsite = "website" // the website is gone
)

// Broker is what the package uses of the account service.
type Broker interface {
	List(context.Context) ([]hostaccounts.Account, error)
	Create(context.Context, hostaccounts.CreateInput, string) (hostaccounts.Account, error)
	SetState(context.Context, string, hostaccounts.StateInput, string) (hostaccounts.Account, error)
	SetPlan(context.Context, string, hostaccounts.PlanInput, string) (hostaccounts.Account, error)
	SetWeb(context.Context, string, hostaccounts.WebInput, string) (hostaccounts.WebResult, error)
	Delete(context.Context, string, hostaccounts.DeleteInput, string) (hostaccounts.Account, error)
	hostaccounts.ProtectionService
	hostaccounts.GitPreviewService
	ListFiles(ctx context.Context, id, path, actor string) (hostaccounts.FileList, error)
	DownloadFile(ctx context.Context, id, path, actor string) (hostaccounts.FileEntry, io.ReadCloser, error)
	UploadFile(ctx context.Context, id string, in hostaccounts.FileUploadInput, body io.Reader, actor string) (hostaccounts.FileEntry, error)
	DeleteFile(ctx context.Context, id, path, actor string) (hostaccounts.FileEntry, error)
	MakeFolder(ctx context.Context, id, path, actor string) (hostaccounts.FileEntry, error)
	ExtractArchive(ctx context.Context, id string, in hostaccounts.FileExtractInput, actor string) (hostaccounts.FileExtract, error)
}

// Certificates gets a website's certificate (acme.Manager).
type Certificates interface {
	Secure(ctx context.Context, accountID, domain string, revision uint64) (uint64, time.Time, error)
}

// Config is what a Runner needs. Address is the server's public IPv4 address;
// without one there are no previews. Certificates may be nil.
type Config struct {
	Dir          string
	Broker       Broker
	Certificates Certificates
	Address      string
	Log          func(string)
	Now          func() time.Time
}

type preview struct {
	Preview
	// next is the next try to bring the preview up to date, or to take it
	// away; secure the next to get its certificate.
	next, secure time.Time
	fails        int
}

type entry struct {
	Site     // without its Previews, which are in previews
	previews []*preview
	// waiting are pull requests without a place.
	waiting []hostaccounts.GitPull
	checked time.Time
	next    time.Time
	fails   int
	// again: something changed while a look was on its way, so another one
	// follows it.
	again bool
}

// later sets the website's next look.
func (e *entry) later(at time.Time) {
	if e.next = at; e.again {
		e.next = time.Time{}
	}
}

// soon has the website looked at next.
func (e *entry) soon() { e.next, e.fails, e.again = time.Time{}, 0, true }

// Runner looks after every website of its list.
type Runner struct {
	config Config
	dir    string
	suffix string // what each preview's address ends in, "" without an address
	mu     sync.Mutex
	sites  map[string]*entry
}

// Open makes or opens the private folder and reads the list.
func Open(c Config) (*Runner, error) {
	dir, err := securestate.Dir(c.Dir)
	if err != nil {
		return nil, err
	}
	if c.Now == nil {
		c.Now = time.Now
	}
	if c.Log == nil {
		c.Log = func(string) {}
	}
	r := &Runner{config: c, dir: dir, suffix: addressSuffix(c.Address), sites: map[string]*entry{}}
	saved, err := r.read()
	if err != nil {
		return nil, err
	}
	for id, s := range saved {
		e := &entry{Site: s}
		for _, p := range s.Previews {
			e.previews = append(e.previews, &preview{Preview: p})
		}
		e.Site.Previews = nil
		r.sites[id] = e
	}
	return r, nil
}

// addressSuffix is ".203-0-113-9.sslip.io" for 203.0.113.9, and "" for an
// address nobody else can reach.
func addressSuffix(address string) string {
	ip, err := netip.ParseAddr(strings.TrimSpace(address))
	if err != nil || !ip.Is4() || ip.IsLoopback() || ip.IsUnspecified() || ip.IsMulticast() || ip.IsLinkLocalUnicast() {
		return ""
	}
	return "." + strings.ReplaceAll(ip.String(), ".", "-") + ".sslip.io"
}

// HasAddress says whether previews can have an address on this server.
func (r *Runner) HasAddress() bool { return r.suffix != "" }

// View is what the website's page shows.
type View struct {
	On       bool
	User     string
	Password string
	Checked  time.Time
	Problem  *Problem
	Previews []Preview
	Waiting  []hostaccounts.GitPull
}

// Get answers a website's previews.
func (r *Runner) Get(id string) View {
	r.mu.Lock()
	defer r.mu.Unlock()
	e := r.sites[id]
	if e == nil {
		return View{}
	}
	v := View{On: !e.Off, User: e.User, Password: e.Password, Checked: e.checked, Problem: e.Problem, Waiting: slices.Clone(e.waiting)}
	for _, p := range e.previews {
		v.Previews = append(v.Previews, p.Preview)
	}
	slices.SortFunc(v.Previews, func(a, b Preview) int { return b.Number - a.Number })
	return v
}

// Is says whether a hosting account is a preview.
func (r *Runner) Is(id string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, e := range r.sites {
		for _, p := range e.previews {
			if p.AccountID == id && id != "" {
				return true
			}
		}
	}
	return false
}

// ErrNoAddress: the server has no public address to make names of.
var ErrNoAddress = errors.New("gitpreviews: the server's public address is not known")

// ErrPreview: a preview has no previews.
var ErrPreview = errors.New("gitpreviews: this website is a preview itself")

// TurnOn puts a website on the list and looks at its repository at once.
func (r *Runner) TurnOn(id, domain string) error {
	if !accountID.MatchString(id) {
		return errors.New("gitpreviews: not a website")
	}
	if r.suffix == "" {
		return ErrNoAddress
	}
	if r.Is(id) {
		return ErrPreview
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	e, before := r.sites[id], Site{}
	if e == nil {
		e = &entry{Site: Site{Domain: domain, Since: r.now(), User: User, Password: newPassword()}}
		r.sites[id] = e
	} else if before = e.Site; !e.Off {
		return nil
	}
	e.Off = false
	e.soon()
	if err := r.write(); err != nil {
		if before.Since.IsZero() {
			delete(r.sites, id)
		} else {
			e.Site = before
		}
		return err
	}
	return nil
}

// TurnOff has every preview of the website taken away.
func (r *Runner) TurnOff(id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	e := r.sites[id]
	if e == nil || e.Off {
		return nil
	}
	e.Off, e.waiting = true, nil
	e.soon()
	if err := r.write(); err != nil {
		e.Off = false
		return err
	}
	return nil
}

// Look has the website looked at now: it was suspended, resumed, deleted or
// got other Git settings.
func (r *Runner) Look(id string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if e := r.sites[id]; e != nil {
		e.soon()
	}
}

func (r *Runner) now() time.Time { return r.config.Now().UTC().Truncate(time.Second) }

// Run works until ctx ends. There is one worker, so a busy repository takes
// one fetch or one unpacking of the server at a time.
func (r *Runner) Run(ctx context.Context) {
	for ctx.Err() == nil {
		if r.step(ctx) {
			continue
		}
		select {
		case <-ctx.Done():
		case <-time.After(pause):
		}
	}
}

// step does the most urgent piece of work, false when there is none: first
// what takes previews away, then the looks at the repositories, then the
// previews that are not up to date, then the certificates.
func (r *Runner) step(ctx context.Context) bool {
	ctx, cancel := context.WithTimeout(ctx, workTime)
	defer cancel()
	now := r.config.Now()
	r.mu.Lock()
	var site string
	var of *entry
	var do *preview
	var at time.Time
	pick := func(due func(*entry, *preview) (time.Time, bool)) bool {
		for id, e := range r.sites {
			for _, p := range e.previews {
				if t, ok := due(e, p); ok && !t.After(now) && (do == nil || t.Before(at)) {
					site, of, do, at = id, e, p, t
				}
			}
		}
		return do != nil
	}
	if pick(func(_ *entry, p *preview) (time.Time, bool) { return p.next, p.Removing != "" }) {
		r.mu.Unlock()
		r.remove(ctx, site, of, do)
		return true
	}
	for id, e := range r.sites {
		if !e.next.After(now) && (of == nil || e.next.Before(of.next)) {
			site, of = id, e
		}
	}
	if of != nil {
		r.mu.Unlock()
		r.look(ctx, site, of)
		return true
	}
	if pick(func(e *entry, p *preview) (time.Time, bool) {
		return p.next, !e.Off && !p.Suspended && p.Removing == "" && p.Live != p.Commit
	}) {
		r.mu.Unlock()
		r.build(ctx, site, of, do)
		return true
	}
	if r.config.Certificates != nil && pick(func(e *entry, p *preview) (time.Time, bool) {
		return p.secure, !e.Off && !p.Suspended && p.Removing == "" && p.Live != "" && !p.Secure
	}) {
		r.mu.Unlock()
		r.certify(ctx, do)
		return true
	}
	r.mu.Unlock()
	return false
}

// change changes the list and writes it. A disk that refuses it costs work
// that is done again after the panel starts next, never an account nobody
// knows of: those are written down before they are made (reconcile).
func (r *Runner) change(do func()) {
	r.mu.Lock()
	defer r.mu.Unlock()
	do()
	if err := r.write(); err != nil {
		r.config.Log("Git previews: what was done was not written down: " + err.Error())
	}
}

// wait is the time to the next try after fails of them.
func wait(fails int) time.Duration { return min(Interval<<min(fails, 8), maxInterval) }

// trouble is err as a Problem that goes on since an earlier one of its kind.
func (r *Runner) trouble(before *Problem, err error) *Problem {
	p := &Problem{Code: ProblemServer, Detail: detail(err), Since: r.now()}
	var refused *hostaccounts.FileError
	switch {
	case errors.As(err, &refused):
		p.Code, p.Detail = refused.Code, refused.Detail
	case errors.Is(err, hostaccounts.ErrWebRejected), errors.Is(err, hostaccounts.ErrPHPMissing):
		p.Code = ProblemRejected
	case errors.Is(err, hostaccounts.ErrConflict):
		p.Code = ProblemBusy
	case errors.Is(err, errOldHelper):
		p.Code = ProblemOldHelper
	}
	if before != nil && before.Code == p.Code {
		p.Since = before.Since
	}
	return p
}

// detail is an error as one line that may be kept and shown.
func detail(err error) string {
	text := strings.Join(strings.Fields(err.Error()), " ")
	for !sitefiles.ValidDetail(text) && text != "" {
		text = text[:len(text)/2]
	}
	return text
}

var errOldHelper = errors.New("the panel helper does not know this operation")

func find(accounts []hostaccounts.Account, is func(hostaccounts.Account) bool) (hostaccounts.Account, bool) {
	if i := slices.IndexFunc(accounts, is); i >= 0 {
		return accounts[i], true
	}
	return hostaccounts.Account{}, false
}

// account finds a preview's account: the one with the name and the address
// that were made up for it, and with its ID once that is known. Nothing else
// is ever changed or deleted.
func (p *Preview) account(accounts []hostaccounts.Account) (hostaccounts.Account, bool) {
	return find(accounts, func(a hostaccounts.Account) bool {
		return a.Username == p.Username && a.Domain == p.Domain && (p.AccountID == "" || p.AccountID == a.ID)
	})
}

// look compares the website's previews with its repository.
func (r *Runner) look(ctx context.Context, id string, e *entry) {
	later := func(err error) {
		r.mu.Lock()
		defer r.mu.Unlock()
		e.later(r.config.Now().Add(wait(e.fails)))
		if err != nil {
			e.fails++
		}
	}
	r.mu.Lock()
	e.again = false
	off := e.Off
	r.mu.Unlock()
	accounts, err := r.config.Broker.List(ctx)
	if err != nil {
		later(err)
		return
	}
	parent, there := find(accounts, func(a hostaccounts.Account) bool { return a.ID == id })
	if !there || off {
		why := RemovingOff
		if !there {
			why = RemovingWebsite
		}
		r.end(id, e, why)
		return
	}
	if !r.follow(ctx, e, parent, accounts) || parent.State != "active" {
		later(nil)
		return
	}
	status, err := r.config.Broker.GitPulls(ctx, id, Actor)
	var refused *hostaccounts.FileError
	switch {
	case errors.As(err, &refused) && refused.Code == sitefiles.ErrGitNotConnected:
		r.end(id, e, RemovingOff)
		return
	case errors.Is(err, hostaccounts.ErrNotFound):
		// The website is there, so what is missing is the operation.
		err = errOldHelper
	case err == nil && status.Pulls == nil:
		err = hostaccounts.ErrUnavailable
	}
	if stopped(ctx) {
		return
	}
	if err != nil {
		quiet := refused != nil && refused.Code == sitefiles.ErrGitBusy || refused == nil && errors.Is(err, hostaccounts.ErrConflict)
		if !quiet {
			r.change(func() { e.Problem = r.trouble(e.Problem, err) })
		}
		later(err)
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if e.Off {
		return // turned off meanwhile: the next step begins with that
	}
	before, known := e.Site, slices.Clone(e.previews)
	r.reconcile(e, status.Source.URL, *status.Pulls)
	e.Problem = nil
	if err := r.write(); err != nil {
		// A preview that is not written down is not made.
		e.Site, e.previews = before, known
		e.Problem = &Problem{Code: ProblemNotSaved, Detail: detail(err), Since: r.now()}
	}
	e.checked, e.fails = r.config.Now(), 0
	e.later(r.config.Now().Add(Interval))
}

// end marks every preview of the website for removal, and forgets the
// website when it has none.
func (r *Runner) end(id string, e *entry, why string) {
	r.change(func() {
		e.Off, e.waiting, e.Problem = true, nil, nil
		for _, p := range e.previews {
			if p.Removing == "" {
				p.Removing, p.next, p.fails = why, time.Time{}, 0
			}
		}
		e.later(r.config.Now().Add(Interval))
		if len(e.previews) == 0 {
			delete(r.sites, id)
		}
	})
}

// follow suspends and resumes the previews with their website, and forgets
// those somebody deleted by hand. False when that did not work out yet.
func (r *Runner) follow(ctx context.Context, e *entry, parent hostaccounts.Account, accounts []hostaccounts.Account) bool {
	r.mu.Lock()
	previews := slices.Clone(e.previews)
	r.mu.Unlock()
	for _, p := range previews {
		a, there := p.account(accounts)
		switch {
		case p.Removing != "":
		case !there && p.AccountID != "":
			r.change(func() {
				if e.Ended == nil {
					e.Ended = map[string]string{}
				}
				e.Ended[p.Branch] = p.Commit
				e.drop(p)
			})
		case parent.State == "suspended" && !p.Suspended:
			if there && a.State == "active" {
				if _, err := r.config.Broker.SetState(ctx, a.ID, hostaccounts.StateInput{State: "suspended", ExpectedRevision: a.Revision, Reason: "The website this is a preview for was suspended"}, Actor); err != nil {
					return false
				}
			}
			r.change(func() { p.Suspended = true })
		case parent.State == "active" && p.Suspended:
			if there && a.State == "suspended" {
				if _, err := r.config.Broker.SetState(ctx, a.ID, hostaccounts.StateInput{State: "active", ExpectedRevision: a.Revision, Reason: "The website this is a preview for was resumed"}, Actor); err != nil {
					return false
				}
			}
			r.change(func() { p.Suspended = false })
		}
	}
	return true
}

func (e *entry) drop(p *preview) {
	e.previews = slices.DeleteFunc(slices.Clone(e.previews), func(q *preview) bool { return q == p })
}

// reconcile brings the list of previews in line with the pull requests that
// were found. It is called with the lock held, and touches no account.
func (r *Runner) reconcile(e *entry, url string, found hostaccounts.GitPulls) {
	if e.URL != url {
		// Nothing of the other repository is known here.
		for _, p := range e.previews {
			if p.Removing == "" {
				p.Removing, p.next, p.fails = RemovingSource, time.Time{}, 0
			}
		}
		e.URL, e.Ended = url, nil
	}
	open := map[string]hostaccounts.GitPull{}
	for _, pull := range found.Open {
		if _, there := open[pull.Branch]; !there {
			open[pull.Branch] = pull
		}
	}
	ended := map[string]string{}
	for branch, commit := range e.Ended {
		if pull, there := open[branch]; there && pull.Commit == commit || !there && found.More {
			ended[branch] = commit
		}
	}
	taken := map[string]bool{}
	for _, p := range e.previews {
		taken[p.Branch] = true
		if p.Removing != "" {
			continue
		}
		pull, there := open[p.Branch]
		switch {
		case !there && found.More:
		case !there:
			if p.Missed++; p.Missed >= missesToRemove {
				p.Removing, p.next, p.fails = RemovingGone, time.Time{}, 0
			}
		case pull.Commit != p.Commit:
			p.Missed = 0
			p.Commit, p.Moved = pull.Commit, r.now()
			// A new commit is a new chance, but not sooner than the last
			// update and its rest.
			if p.fails > 0 {
				p.next, p.fails = time.Time{}, 0
			}
		case r.now().Sub(p.Moved) >= MaxAge:
			p.Removing, p.next, p.fails = RemovingAge, time.Time{}, 0
			ended[p.Branch] = p.Commit
		default:
			p.Missed = 0
		}
	}
	e.Ended = ended
	if len(ended) == 0 {
		e.Ended = nil
	}
	all := 0
	for _, s := range r.sites {
		all += len(s.previews)
	}
	e.waiting = nil
	for _, pull := range found.Open {
		if taken[pull.Branch] || ended[pull.Branch] != "" || open[pull.Branch].Number != pull.Number {
			continue
		}
		if len(e.previews) >= MaxPerSite || all >= MaxPerServer {
			e.waiting = append(e.waiting, pull)
			continue
		}
		all++
		e.previews = append(e.previews, &preview{Preview: Preview{Number: pull.Number, Branch: pull.Branch, Commit: pull.Commit, Moved: r.now(),
			Username: "pv" + token(4), Domain: fmt.Sprintf("pr%d-%s%s", pull.Number, token(3), r.suffix)}})
	}
}

// remove takes a preview away.
func (r *Runner) remove(ctx context.Context, id string, e *entry, p *preview) {
	err := r.delete(ctx, id, p.Preview)
	if stopped(ctx) {
		return
	}
	r.change(func() {
		if err != nil {
			p.Problem = r.trouble(p.Problem, err)
			p.next = r.config.Now().Add(wait(p.fails))
			p.fails++
			return
		}
		e.drop(p)
		if len(e.previews) == 0 && e.Off {
			delete(r.sites, id)
		}
		// Somebody may be waiting for the place.
		for _, other := range r.sites {
			if len(other.waiting) > 0 {
				other.next = time.Time{}
			}
		}
	})
}

func (r *Runner) delete(ctx context.Context, id string, p Preview) error {
	accounts, err := r.config.Broker.List(ctx)
	if err != nil {
		return err
	}
	a, there := p.account(accounts)
	if !there || a.ID == id {
		return nil
	}
	const reason = "Preview of a pull request removed"
	_, err = r.config.Broker.Delete(ctx, a.ID, hostaccounts.DeleteInput{ExpectedRevision: a.Revision, Reason: reason}, Actor)
	if errors.Is(err, hostaccounts.ErrDeleteBusy) && a.State == "active" {
		// Its programs kept running: a suspended account has none.
		if a, err = r.config.Broker.SetState(ctx, a.ID, hostaccounts.StateInput{State: "suspended", ExpectedRevision: a.Revision, Reason: reason}, Actor); err == nil {
			_, err = r.config.Broker.Delete(ctx, a.ID, hostaccounts.DeleteInput{ExpectedRevision: a.Revision, Reason: reason}, Actor)
		}
	}
	if errors.Is(err, hostaccounts.ErrNotFound) {
		return nil
	}
	return err
}
