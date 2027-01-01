package wizard

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"time"

	"sifruno/internal/acme"
	"sifruno/internal/hostaccounts"
	"sifruno/internal/securestate"
)

// Websites made for a reseller (internal/operator/reseller_websites.go). The
// job is an admin's in every step; what differs is around it: the panel's
// logins say whether it may start and whose the finished website becomes,
// the domain may not reach into somebody else's name, and the reseller reads
// the job without what concerns the server or anybody else (ForReseller).

// For is the login a website is made for. Since is when that login was made,
// so that a later one with the same name is not taken for it.
type For struct {
	Login string `json:"login"`
	Since string `json:"since,omitempty"`
	// Customer is the reseller's customer the website was asked for, or "".
	Customer string `json:"customer,omitempty"`
	// Given says whose lists the finished website is on, "" until that is
	// decided. Why is for an admin, when it is nobody's.
	Given string `json:"given,omitempty"`
	Why   string `json:"why,omitempty"`
}

const (
	// GivenReseller: the reseller's list. It was asked for no customer, or
	// for one that was not the reseller's any more when it was ready.
	GivenReseller = "reseller"
	// GivenCustomer: the reseller's list and its customer's.
	GivenCustomer = "customer"
	// GivenNobody: the website stays with the admin alone.
	GivenNobody = "nobody"
)

// same reports whether both name one login.
func (f For) same(other For) bool { return f.Login == other.Login && f.Since == other.Since }

// forFile is beside the job file and says whom its jobs are for, by job ID.
// It is apart because a release from before this one sets a job file with a
// field it does not know aside and starts without jobs, and the succeeded
// jobs are how the panel knows its websites: after going back to such a
// release, Websites would be empty and the nightly backup would copy nothing.
// That release leaves this file alone.
const forFile = "reseller-jobs.json"

type forData struct {
	Version int            `json:"version"`
	Jobs    map[string]For `json:"jobs"`
}

// readFor gives the jobs just read whom they are for. A file that cannot be
// used is set aside like a job file: the panel starts, and those jobs are the
// admin's alone.
func (s *Store) readFor() error {
	path := filepath.Join(s.dir, forFile)
	if err := securestate.CheckPath(path); err != nil {
		return err
	}
	raw, err := readForFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	var data forData
	if err == nil {
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.DisallowUnknownFields()
		if e := dec.Decode(&data); e != nil || dec.More() || data.Version != storeVersion {
			err = errors.New("it is not a record this release can read")
		}
	}
	if err != nil {
		aside, aerr := setAside(path)
		if aerr != nil {
			return fmt.Errorf("%v, and moving it aside failed: %w", err, aerr)
		}
		fmt.Fprintf(logOutput, "website jobs: %s could not be used (%v); moved it to %s, so the websites being made for resellers stay with the admin\n", path, err, aside)
		return nil
	}
	s.forRaw = raw
	for i := range s.jobs {
		if f, ok := data.Jobs[s.jobs[i].ID]; ok && f.Login != "" {
			s.jobs[i].For = &f
		}
	}
	return nil
}

func readForFile(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, maxStoreBytes+1))
	if err == nil && len(raw) > maxStoreBytes {
		err = errors.New("it is too large")
	}
	return raw, err
}

// writeForLocked saves whom the jobs are for, when that changed. There is no
// file until a reseller makes a website.
func (s *Store) writeForLocked() error {
	data := forData{Version: storeVersion, Jobs: map[string]For{}}
	for _, j := range s.jobs {
		if j.For != nil {
			data.Jobs[j.ID] = *j.For
		}
	}
	if len(data.Jobs) == 0 && s.forRaw == nil {
		return nil
	}
	raw, err := json.Marshal(data)
	if err != nil {
		return err
	}
	if raw = append(raw, '\n'); bytes.Equal(raw, s.forRaw) {
		return nil
	}
	path := filepath.Join(s.dir, forFile)
	if err = securestate.CheckPath(path); err != nil {
		return err
	}
	if err = replaceFile(path, raw); err != nil {
		return err
	}
	s.forRaw = raw
	return nil
}

// maxStartsPerHour bounds how many websites one reseller starts in an hour.
// The server makes one at a time for everyone, and one that fails takes no
// place of the reseller's number, so only this keeps a reseller from starting
// the next one for ever while nobody else gets a turn.
const maxStartsPerHour = 10

// Asked is what the panel adds to a reseller's request.
type Asked struct {
	For For
	// Admit asks the panel's logins whether the login may have one more
	// website now. It calls take, with how many websites the login has and
	// how many it may have, while no login can change. Nothing starts unless
	// both answer nil.
	Admit func(take func(has, most int) error) error
	// Free refuses the domain when the login may not use it, given every
	// hosting account on this server.
	Free func([]hostaccounts.Account) error
}

// StartFor is Start for a reseller's website.
func (r *Runner) StartFor(ctx context.Context, in Input, actor string, asked Asked) (Job, error) {
	return r.start(ctx, in, actor, &asked)
}

// reserveFor is reserve for a reseller. What it has, what is being made for
// it, and what is made and not on its list yet, count together.
func (r *Runner) reserveFor(domain string, f For, has, most int) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	making, lately := r.store.madeFor(f, time.Now().Add(-time.Hour))
	switch {
	case has+making >= most:
		what := fmt.Sprintf("You have %d websites", has)
		if has == 1 {
			what = "You have 1 website"
		}
		if making > 0 {
			what += fmt.Sprintf(" and %d more being made", making)
		}
		return refuse(ErrConflict, "%s, and your host lets you have %d in all, so no website was started. Ask your host for more.", what, most)
	case lately >= maxStartsPerHour:
		return refuse(ErrConflict, "You started %d websites in the last hour, as many as one login may, so that others get their turn. No website was started. Try again in an hour.", lately)
	case len(r.running) >= maxRunning:
		return refuse(ErrConflict, "Another website is being made on this server right now, and it makes one at a time, so yours was not started. Wait a few minutes, then try again.")
	}
	r.running[domain] = ""
	return nil
}

// madeFor counts the jobs of this login whose website will be on its list and
// is not yet, and those started after since.
func (s *Store) madeFor(f For, since time.Time) (making, started int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, j := range s.jobs {
		if j.For == nil || !j.For.same(f) {
			continue
		}
		if j.State == StateRunning || j.ungiven() {
			making++
		}
		if at, err := time.Parse(timestampStyle, j.CreatedAt); err == nil && at.After(since) {
			started++
		}
	}
	return making, started
}

// Making is how many websites are being made for the login, the finished ones
// that are not on its list yet included.
func (r *Runner) Making(f For) int {
	making, _ := r.store.madeFor(f, time.Now())
	return making
}

// ungiven reports whether the job made a website for a reseller, or a test
// copy, and nobody decided yet whose it becomes.
func (j Job) ungiven() bool {
	waits := j.For != nil && j.For.Given == "" || j.For == nil && j.CopyOf != nil && !j.CopyOf.given
	return waits && j.namesSite() && j.Result != nil && j.Result.AccountID != ""
}

// Give puts a finished website on the lists of whom it was made for, and
// answers one of the Given values, with why when it is GivenNobody. copyOf is
// the website a test copy was made of, or "": whoever has that gets the copy.
// For one an admin made f is empty, and so is given. It must answer the same when it is
// asked again. An error means that nothing was saved and it is worth asking
// again.
type Give func(f For, copyOf, accountID string) (given, why string, err error)

// GiveWith sets what hands finished websites over, and hands over what a
// panel that stopped had left.
func (r *Runner) GiveWith(give Give) {
	r.mu.Lock()
	r.give = give
	r.mu.Unlock()
	r.giveFinished()
}

// giveFinished hands every finished website over that is not yet. It runs
// when a website is ready, when the panel starts, and when a reseller reads
// its jobs, so that a failure to save the lists is made good by itself.
//
// The lists are saved before the job says so: a panel that stops in between
// asks again at its next start. giving keeps two from asking at once, and a
// website from being given while its delete is recorded (RemoveSite). Neither
// the runner's nor the store's lock is held while the logins are asked: they
// ask the runner with theirs held (reserveFor).
func (r *Runner) giveFinished() {
	r.giving.Lock()
	defer r.giving.Unlock()
	r.mu.Lock()
	give := r.give
	r.mu.Unlock()
	if give == nil {
		return
	}
	for _, j := range r.store.pick(maxSucceeded, Job.ungiven) {
		who, copyOf := For{}, ""
		if j.For != nil {
			who = *j.For
		}
		if j.CopyOf != nil {
			copyOf = j.CopyOf.AccountID
		}
		given, why, err := give(who, copyOf, j.Result.AccountID)
		if err != nil {
			fmt.Fprintf(logOutput, "website job %s: %s is ready, but putting it on the list of %s failed, and is tried again: %v\n", j.ID, j.Domain, cmp.Or(who.Login, "its website's customers"), err)
			continue
		}
		// The list is saved; the job is asked for again when this is not.
		if _, err := r.store.update(j.ID, func(j *Job) error {
			if j.For != nil {
				j.For.Given, j.For.Why = given, why
			} else if j.CopyOf != nil {
				j.CopyOf.Note = why
			}
			if j.CopyOf != nil {
				j.CopyOf.given = true
			}
			return nil
		}); err != nil {
			fmt.Fprintf(logOutput, "website job %s: %s is on the list of %s, but the job could not record it: %v\n", j.ID, j.Domain, cmp.Or(who.Login, "its website's customers"), err)
		}
	}
}

// JobFor is one of the login's own jobs, as ForReseller shows it.
func (r *Runner) JobFor(f For, id string) (Job, bool) {
	r.giveFinished()
	j, ok := r.store.Get(id)
	if !ok || j.For == nil || !j.For.same(f) {
		return Job{}, false
	}
	return j.ForReseller(), true
}

// JobsFor are the login's own newest jobs, newest first, as many as List
// answers.
func (r *Runner) JobsFor(f For) []Job {
	r.giveFinished()
	out := r.store.pick(maxListed, func(j Job) bool { return j.For != nil && j.For.same(f) })
	for i := range out {
		out[i] = out[i].ForReseller()
	}
	return out
}

// pick returns copies of the newest jobs that want accepts, newest first, at
// most limit. want runs under the store's lock and must not change the job.
func (s *Store) pick(limit int, want func(Job) bool) []Job {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []Job{}
	for i := len(s.jobs) - 1; i >= 0 && len(out) < limit; i-- {
		if want(s.jobs[i]) {
			out = append(out, s.jobs[i].clone())
		}
	}
	return out
}

// Texts a reseller reads instead of an admin's.
const (
	resellerWhat     = "The website could not be made."
	resellerWhy      = "The server could not finish this step."
	resellerNext     = "Try again. If it fails again, or the domain is then said to be in use, ask your host, and give them the job number under Technical details."
	resellerLeft     = "Some of it may still be on the server, so the domain may not be free. Ask your host, and give them the job number under Technical details."
	resellerNoHTTPS  = "The website has no certificate yet, so it uses http. Ask your host about HTTPS."
	resellerNotGiven = "The website was made, but it is not on your list. Ask your host for it."
)

// resellerSSL are the reasons for a website without a certificate that whoever
// has its domain can put right. The others are the server's.
var resellerSSL = []acme.Reason{acme.ReasonRateLimit, acme.ReasonName, acme.ReasonCAA, acme.ReasonDNS, acme.ReasonConnection, acme.ReasonElsewhere}

// ForReseller is the job as the reseller it is made for reads it. A failure
// says what to do without the server's own words, which are written for who
// runs it and can name another account. The website is ready only when it is
// on the reseller's list: until then the job still runs.
func (j Job) ForReseller() Job {
	j = j.clone()
	if j.CopyOf != nil {
		j.CopyOf.Note = ""
	}
	if j.For != nil {
		j.For.Since, j.For.Why = "", ""
		switch {
		case j.State != StateSucceeded:
		case j.For.Given == "":
			j.State, j.Result = StateRunning, nil
		case j.For.Given == GivenNobody:
			j.State, j.Result = StateFailed, nil
			j.Error = &Failure{What: resellerNotGiven, Next: "Give your host the job number under Technical details."}
			return j.withoutServerWords()
		}
	}
	if j.State == StateFailed {
		next := resellerNext
		if slices.ContainsFunc(j.Steps, func(s Step) bool { return s.State == StepDone }) {
			next = resellerLeft
		}
		failed := &Failure{What: resellerWhat, Why: resellerWhy, Next: next}
		if j.Error != nil {
			failed.Step = j.Error.Step
			if j.Error.What == restartWhat {
				failed.What, failed.Why = restartWhat, "The panel stopped before the website was finished."
				failed.Next = resellerLeft
			}
			if j.CopyOf != nil {
				failed.What = j.Error.What
				if j.CopyOf.owner != nil {
					failed.Why, failed.Next = j.CopyOf.owner.Why, j.CopyOf.owner.Next
				}
				if j.Error.What == copyRestartWhat && j.Error.Next != copyRestartOld {
					failed.Why, failed.Next = j.Error.Why, j.Error.Next
				}
			}
		}
		j.Error = failed
	}
	if j.State == StateRunning {
		// A step that failed is recorded, in the server's words, while what
		// the job made is still being undone (run.fail).
		j.Error = nil
	}
	return j.withoutServerWords()
}

// withoutServerWords takes the technical details, and the messages that are
// for who runs the server, out of the steps. It changes the job it is given.
func (j Job) withoutServerWords() Job {
	for i := range j.Steps {
		s := &j.Steps[i]
		theirs := s.Name == StepSSL && s.State == StepSkipped && s.Message != "" &&
			!slices.ContainsFunc(resellerSSL, func(r acme.Reason) bool { return s.Message == sslWhy(r, j.Domain) })
		switch {
		case theirs:
			s.Message, s.Technical = resellerNoHTTPS, ""
		case s.Name != StepSSL:
			s.Technical = ""
		}
		if s.State == StepFailed {
			s.Message, s.Technical = resellerWhy, ""
			if j.CopyOf != nil && j.CopyOf.owner != nil {
				s.Message = j.CopyOf.owner.Why
			}
		}
	}
	return j
}

// Settle waits, at most limit, for a new website that is being made, so that
// a panel that is stopped does not leave half of one: a job the panel stops in
// the middle of fails, and an admin clears up after it (interrupted). A move
// and a test copy are not waited for, since they can take hours; what half a
// copy left is removed when the panel starts again (ClearCopies).
func (r *Runner) Settle(limit time.Duration) {
	for end := time.Now().Add(limit); r.makingOne() && time.Now().Before(end); {
		time.Sleep(100 * time.Millisecond)
	}
}

func (r *Runner) makingOne() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, id := range r.running {
		if j, ok := r.store.Get(id); ok && j.Kind != KindMigration && j.CopyOf == nil {
			return true
		}
	}
	return false
}
