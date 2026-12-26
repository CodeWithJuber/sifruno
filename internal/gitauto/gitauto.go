// Package gitauto deploys a website from Git by itself: every five minutes
// it asks the website's Git host for the branch's newest commit, and
// deploys when there is a new one. The Git host needs no access to this
// server and nothing has to be set up there, which a webhook would need.
//
// The deploy is the one the page's button starts (internal/sitefiles), as
// the website's own user, and it never replaces a file that did not come
// from Git or was changed on the website: such a deploy waits, and the page
// says so. The panel keeps which websites deploy by themselves, and what
// became of the last try, in one private JSON file of its own.
package gitauto

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sync"
	"time"

	"sifruno/internal/hostaccounts"
	"sifruno/internal/securestate"
	"sifruno/internal/sitefiles"
)

const (
	// Interval is how often a website's branch is looked at.
	Interval = 5 * time.Minute
	// maxInterval is how far the looks go apart while they fail.
	maxInterval = time.Hour
	// rest is how many times as long as a look took the website waits for the
	// next one, so that one whose looks are slow leaves the workers to others.
	rest = 4
	// workers is how many websites are looked at or deployed at once, so one
	// large deploy does not hold up every other website.
	workers = 2
	// pause is how often a worker with nothing to do asks again.
	pause = 5 * time.Second
	// deployTime is longer than the account service lets a deploy run.
	deployTime = 16 * time.Minute
	// Actor is who the account service and the record of changes are told.
	Actor = "automatic"

	fileName     = "websites.json"
	maxFileBytes = 8 << 20
)

// Files deploys (hostaccounts.FilesService).
type Files interface {
	DeployGit(ctx context.Context, id string, in hostaccounts.GitDeployInput, actor string) (hostaccounts.GitStatus, error)
}

// Config is what a Runner needs. Deployed, when set, is told of each try
// that put files in place, or that stopped for files in the way.
type Config struct {
	Dir      string
	Files    Files
	Deployed func(id, domain string, placed bool)
	Log      func(string)
	Now      func() time.Time
}

// Site is one website that deploys by itself, as it is kept.
type Site struct {
	Domain string    `json:"domain"`
	Since  time.Time `json:"since"`
	// Seen is the newest commit a deploy has dealt with: its files are in
	// place, or it is Waiting. "" deploys whatever is newest.
	Seen    string   `json:"seen,omitempty"`
	Waiting *Waiting `json:"waiting,omitempty"`
	Problem *Problem `json:"problem,omitempty"`
}

// Waiting is a new commit that was not put in place, because files of the
// website's own are in the way.
type Waiting struct {
	Commit string    `json:"commit"`
	Taken  int       `json:"taken"`
	Edited int       `json:"edited"`
	Since  time.Time `json:"since"`
}

// Problem is why the last look failed: a sitefiles error code and what git
// said, since the first look in a row that ended so.
type Problem struct {
	Code   string    `json:"code"`
	Detail string    `json:"detail,omitempty"`
	Since  time.Time `json:"since"`
}

type entry struct {
	Site
	checked time.Time // the last look that got an answer, since the panel started
	next    time.Time
	fails   int
	busy    bool
	// change counts what was changed here meanwhile: a look that began
	// before such a change says nothing about the website now.
	change uint64
}

type file struct {
	Version  int             `json:"version"`
	Websites map[string]Site `json:"websites"`
}

// ErrUnreadable: the file is there but is not a record this package wrote.
var ErrUnreadable = errors.New("gitauto: the saved list of websites could not be read")

var (
	accountID = regexp.MustCompile(`^[a-f0-9]{32}$`)
	commitID  = regexp.MustCompile(`^[a-f0-9]{40}$`)
)

// Runner looks at every website of its list in turn.
type Runner struct {
	config Config
	dir    string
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
	r := &Runner{config: c, dir: dir, sites: map[string]*entry{}}
	saved, err := r.read()
	if err != nil {
		return nil, err
	}
	for id, s := range saved {
		r.sites[id] = &entry{Site: s}
	}
	return r, nil
}

// Get answers a website's entry, when its last look got an answer (zero
// before the first since the panel started), and whether it deploys by
// itself.
func (r *Runner) Get(id string) (Site, time.Time, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	e := r.sites[id]
	if e == nil {
		return Site{}, time.Time{}, false
	}
	return e.Site, e.checked, true
}

// TurnOn puts a website on the list and looks at it at once. seen is the
// commit whose files are in place, "" when that is not known. A website on
// the list already stays as it is.
func (r *Runner) TurnOn(id, domain, seen string) error {
	if !accountID.MatchString(id) || (seen != "" && !commitID.MatchString(seen)) {
		return errors.New("gitauto: not a website or a commit")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.sites[id] != nil {
		return nil
	}
	r.sites[id] = &entry{Site: Site{Domain: domain, Since: r.now(), Seen: seen}, next: r.config.Now()}
	if err := r.write(); err != nil {
		delete(r.sites, id)
		return err
	}
	return nil
}

// TurnOff takes a website off the list. A deploy that runs goes on.
func (r *Runner) TurnOff(id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.drop(id)
}

func (r *Runner) drop(id string) error {
	e := r.sites[id]
	if e == nil {
		return nil
	}
	delete(r.sites, id)
	if err := r.write(); err != nil {
		r.sites[id] = e
		return err
	}
	return nil
}

// Changed says that the website's Git settings were saved again, so what is
// known of the branch may no longer be so; seen is as for TurnOn. The next
// look comes after the usual time, so a new repository can be given the
// website's key first.
func (r *Runner) Changed(id, seen string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if e := r.sites[id]; e != nil {
		e.change++
		e.Seen, e.Waiting, e.Problem = seen, nil, nil
		e.checked = time.Time{}
		r.later(e, false, 0)
		r.keep()
	}
}

// Deployed takes what a deploy by hand did.
func (r *Runner) Deployed(id string, run hostaccounts.GitRun) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if e := r.sites[id]; e != nil {
		e.change++
		r.took(e, run, 0)
		r.keep()
	}
}

// took takes a deploy's answer; spent is how long the deploy ran.
func (r *Runner) took(e *entry, run hostaccounts.GitRun, spent time.Duration) {
	e.checked, e.Problem = r.config.Now(), nil
	r.later(e, false, spent)
	if run.Same || e.Waiting.asks(run) {
		return
	}
	e.Seen, e.Waiting = run.Commit, nil
	if !run.Placed {
		e.Waiting = &Waiting{Commit: run.Commit, Taken: run.Taken, Edited: run.Edited, Since: r.now()}
	}
}

// asks reports whether run ended in the question that is waiting already.
func (w *Waiting) asks(run hostaccounts.GitRun) bool {
	return w != nil && !run.Placed && w.Commit == run.Commit && w.Taken == run.Taken && w.Edited == run.Edited
}

// later sets the next look: after Interval, after a failure twice as long
// as the time before, and never sooner than rest times what this look took;
// all up to maxInterval.
func (r *Runner) later(e *entry, failed bool, spent time.Duration) {
	wait := Interval
	if !failed {
		e.fails = 0
	} else {
		wait = min(Interval<<min(e.fails, 8), maxInterval)
		e.fails++
	}
	e.next = r.config.Now().Add(max(wait, min(rest*spent, maxInterval)))
}

func (r *Runner) now() time.Time { return r.config.Now().UTC().Truncate(time.Second) }

// Run looks at the websites until ctx ends.
func (r *Runner) Run(ctx context.Context) {
	var work sync.WaitGroup
	for range workers {
		work.Go(func() {
			for ctx.Err() == nil {
				if r.look(ctx) {
					continue
				}
				select {
				case <-ctx.Done():
				case <-time.After(pause):
				}
			}
		})
	}
	work.Wait()
}

// look takes the website that has waited longest and deploys its branch
// when that has a new commit. False when none is due.
func (r *Runner) look(ctx context.Context) bool {
	r.mu.Lock()
	var id string
	var e *entry
	now := r.config.Now()
	for i, s := range r.sites {
		if !s.busy && !s.next.After(now) && (e == nil || s.next.Before(e.next)) {
			id, e = i, s
		}
	}
	if e == nil {
		r.mu.Unlock()
		return false
	}
	e.busy = true
	seen, domain, change, waiting := e.Seen, e.Domain, e.change, e.Waiting
	r.mu.Unlock()

	within, cancel := context.WithTimeout(ctx, deployTime)
	status, err := r.config.Files.DeployGit(within, id, hostaccounts.GitDeployInput{Unless: seen}, Actor)
	cancel()
	if err == nil && status.Run == nil {
		err = hostaccounts.ErrUnavailable
	}
	if ctx.Err() == nil && err == nil && !status.Run.Same && !waiting.asks(*status.Run) && r.config.Deployed != nil {
		r.config.Deployed(id, domain, status.Run.Placed)
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	e.busy = false
	if ctx.Err() != nil || r.sites[id] != e || e.change != change {
		return true
	}
	before, spent := e.Site, r.config.Now().Sub(now)
	var refused *hostaccounts.FileError
	switch {
	case err == nil:
		r.took(e, *status.Run, spent)
	case errors.Is(err, hostaccounts.ErrNotFound), errors.As(err, &refused) && refused.Code == sitefiles.ErrGitNotConnected:
		// The website is gone, or its Git settings are.
		if err := r.drop(id); err != nil {
			r.config.Log("automatic Git deploys: " + err.Error())
			r.later(e, true, spent)
		}
		return true
	case refused != nil && refused.Code != sitefiles.ErrGitBusy:
		e.checked = r.config.Now()
		if p := e.Problem; p == nil || p.Code != refused.Code || p.Detail != refused.Detail {
			since := r.now()
			if p != nil && p.Code == refused.Code {
				since = p.Since
			}
			e.Problem = &Problem{Code: refused.Code, Detail: refused.Detail, Since: since}
		}
		r.later(e, true, spent)
	default:
		// Suspended, busy, or the account service did not answer: nothing is
		// known about the branch, so nothing is said.
		r.later(e, false, spent)
	}
	if e.Site != before {
		r.keep()
	}
	return true
}

// keep writes the list after a look. A disk that refuses it costs a look
// that finds the same again after the panel starts next.
func (r *Runner) keep() {
	if err := r.write(); err != nil {
		r.config.Log("automatic Git deploys: what the last look found was not kept: " + err.Error())
	}
}

func (r *Runner) path() string { return filepath.Join(r.dir, fileName) }

func (r *Runner) read() (map[string]Site, error) {
	path := r.path()
	if err := securestate.CheckPath(path); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnreadable, err)
	}
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnreadable, err)
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, maxFileBytes+1))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnreadable, err)
	}
	if len(raw) > maxFileBytes {
		return nil, fmt.Errorf("%w: larger than %d bytes", ErrUnreadable, maxFileBytes)
	}
	var v file
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(&v); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnreadable, err)
	}
	if d.More() || v.Version != 1 {
		return nil, fmt.Errorf("%w: version %d", ErrUnreadable, v.Version)
	}
	for id, s := range v.Websites {
		if !accountID.MatchString(id) || s.Since.IsZero() || (s.Seen != "" && !commitID.MatchString(s.Seen)) ||
			(s.Waiting != nil && (!commitID.MatchString(s.Waiting.Commit) || s.Waiting.Taken < 0 || s.Waiting.Edited < 0)) ||
			(s.Problem != nil && (!sitefiles.ErrorCode(s.Problem.Code) || !sitefiles.ValidDetail(s.Problem.Detail))) {
			return nil, fmt.Errorf("%w: the entry of %q is not one the panel writes", ErrUnreadable, id)
		}
	}
	return v.Websites, nil
}

// write replaces the file atomically: a new 0600 file in the same folder,
// synced, then renamed over the old one, as internal/hostcontact does.
func (r *Runner) write() error {
	v := file{Version: 1, Websites: make(map[string]Site, len(r.sites))}
	for id, e := range r.sites {
		v.Websites[id] = e.Site
	}
	raw, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	path := r.path()
	if err := securestate.CheckPath(path); err != nil {
		return err
	}
	suffix := make([]byte, 8)
	if _, err := rand.Read(suffix); err != nil {
		return err
	}
	tmp := filepath.Join(r.dir, fileName+".tmp-"+hex.EncodeToString(suffix))
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	err = f.Chmod(0600)
	if err == nil {
		_, err = f.Write(raw)
	}
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Rename(tmp, path)
	}
	if err != nil {
		_ = os.Remove(tmp)
		return err
	}
	syncDir(r.dir)
	return nil
}

// syncDir makes the rename durable where the platform allows it.
func syncDir(dir string) {
	if runtime.GOOS == "windows" {
		return
	}
	if d, err := os.Open(dir); err == nil {
		_ = d.Sync()
		_ = d.Close()
	}
}
