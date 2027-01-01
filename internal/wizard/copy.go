package wizard

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"sifruno/internal/dbhost"
	"sifruno/internal/hostaccounts"
	"sifruno/internal/olsweb"
	"sifruno/internal/plans"
	"sifruno/internal/securestate"
)

// A test copy of a WordPress website is a new website like any other: its job
// runs the steps a new WordPress site's does, and the last one copies the
// source instead of installing WordPress (hostaccounts.WordPressCopyService).
// Two things differ. The source is checked before anything is made. And half a
// copy never stays: what a job made and did not finish is taken away, also
// when the Panel helper or the panel itself stopped in the middle of it.

// CopyOf says which website a job's website is a test copy of. Domain is its
// name when the copy was asked for; the website can have another one now, or be
// gone.
type CopyOf struct {
	AccountID string `json:"account_id"`
	Domain    string `json:"domain"`
	// Note is for an admin: whose list the finished copy could not go on.
	Note string `json:"note,omitempty"`

	// given: the copy is on the lists its source is on, or never will be.
	given bool
	// owner is why there is no copy, for the reseller whose website it is.
	// It is nil when the reason is the server's.
	owner *copyWords
	// made is what the job may have left on the server, and nil once that is
	// gone. It stays after a job that succeeded, and means nothing then.
	made *copyMade
}

func (c *CopyOf) clone() *CopyOf {
	if c == nil {
		return nil
	}
	out := *c
	if c.owner != nil {
		w := *c.owner
		out.owner = &w
	}
	if c.made != nil {
		m := *c.made
		out.made = &m
	}
	return &out
}

// copyWords are a failure in plain words.
type copyWords struct {
	Why  string `json:"why"`
	Next string `json:"next"`
}

// copyMade names the hosting account of a copy. Username is saved before the
// account is asked for, AccountID once it is there. Asked is when that was.
type copyMade struct {
	Username  string `json:"username,omitempty"`
	AccountID string `json:"account_id,omitempty"`
	Asked     string `json:"asked,omitempty"`
}

// copyFile is beside the job file and says which jobs made a copy, by job ID.
// It is apart for the reason forFile is: an earlier release would refuse the
// whole job file, and with it every website. It shows a copy as the WordPress
// website it is.
const copyFile = "copy-jobs.json"

type copyRecord struct {
	AccountID string     `json:"account_id"`
	Domain    string     `json:"domain"`
	Note      string     `json:"note,omitempty"`
	Given     bool       `json:"given,omitempty"`
	Owner     *copyWords `json:"owner,omitempty"`
	Made      *copyMade  `json:"made,omitempty"`
}

type copyData struct {
	Version int                   `json:"version"`
	Jobs    map[string]copyRecord `json:"jobs"`
}

// readCopies marks the jobs the copy file names. A file that cannot be used is
// set aside: those websites then show as WordPress websites.
func (s *Store) readCopies() error {
	path := filepath.Join(s.dir, copyFile)
	if err := securestate.CheckPath(path); err != nil {
		return err
	}
	raw, err := readForFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	var data copyData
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
		fmt.Fprintf(logOutput, "website jobs: %s could not be used (%v); moved it to %s, so test copies show as websites of their own\n", path, err, aside)
		return nil
	}
	s.copyRaw = raw
	for i := range s.jobs {
		j := &s.jobs[i]
		if c, ok := data.Jobs[j.ID]; ok && j.Kind == KindWordPress {
			j.CopyOf = &CopyOf{AccountID: c.AccountID, Domain: c.Domain, Note: c.Note, given: c.Given, owner: c.Owner, made: c.Made}
		}
	}
	return nil
}

// writeCopiesLocked saves which jobs made a copy, when that changed. There is
// no file until one is made.
func (s *Store) writeCopiesLocked() error {
	data := copyData{Version: storeVersion, Jobs: map[string]copyRecord{}}
	for _, j := range s.jobs {
		if c := j.CopyOf; c != nil {
			data.Jobs[j.ID] = copyRecord{AccountID: c.AccountID, Domain: c.Domain, Note: c.Note, Given: c.given, Owner: c.owner, Made: c.made}
		}
	}
	if len(data.Jobs) == 0 && s.copyRaw == nil {
		return nil
	}
	raw, err := json.Marshal(data)
	if err != nil {
		return err
	}
	if raw = append(raw, '\n'); bytes.Equal(raw, s.copyRaw) {
		return nil
	}
	path := filepath.Join(s.dir, copyFile)
	if err = securestate.CheckPath(path); err != nil {
		return err
	}
	if err = replaceFile(path, raw); err != nil {
		return err
	}
	s.copyRaw = raw
	return nil
}

const (
	// copyCheckWait is the least the first step of a copy gets: the broker
	// checks the source for at most 8 minutes, then makes the account.
	copyCheckWait = 13 * time.Minute
	copyWait      = hostaccounts.WordPressCopyTimeout + 5*time.Minute
	// copyLimit is for the steps together, which the copy itself outlasts.
	copyLimit = 30 * time.Minute
	// copyClearLimit is for taking a copy away: it waits for a Panel helper
	// that is starting again, and for a step of it that is still ending.
	copyClearLimit = 12 * time.Minute
	copyPollEvery  = 2 * time.Second
	// copyRestLimit is how long a website whose test copy failed waits before
	// another copy of it can start: a copy holds the server's only slot for
	// new websites, and runs the website's own code.
	copyRestLimit = 5 * time.Minute
	// makingLimit is how long after it was asked an account can still appear.
	makingLimit = 5 * time.Minute
	// copyRecordLimit: an unfinished job that was last saved longer ago than
	// this can come from a restored backup of the panel, and its website can be
	// finished and in use since. Nothing is taken away then.
	copyRecordLimit = 24 * time.Hour
)

var copyStepTitles = map[string]string{
	StepAccount:   "Check the website and create the hosting account",
	StepDatabase:  "Create the copy's database",
	StepWordPress: "Copy the website",
}

// websiteCopier is the broker's operations a copy needs, which the broker
// client that the runner is given has.
type websiteCopier interface {
	hostaccounts.WordPressCopyService
	hostaccounts.PHPSettingsService
}

// Copy is the website a copy is made of. ExpectedRevision is the one the
// person saw.
type Copy struct {
	AccountID        string
	ExpectedRevision uint64

	// What start read of it.
	account hostaccounts.Account
}

// validateCopy checks the request for a copy: the domain is all a person
// types.
func validateCopy(in Input) (Input, error) {
	if in.Kind != "" && in.Kind != KindWordPress || in.App != "" || in.Title != "" || in.AdminUser != "" || in.AdminEmail != "" || in.AdminPassword != "" || in.PHPVersion != "" || in.Database || in.DBPassword != "" {
		return in, refuse(ErrInvalid, "A test copy takes everything but its domain from its website.")
	}
	in.Kind = KindWordPress
	if !validDomain(in.Domain) {
		return in, refuseField("domain", "must be a lowercase domain name with at least one dot, such as test.example.com.")
	}
	return in, nil
}

// readSource finds the source among the accounts and gives the copy its PHP
// version and its disk limit, unless a plan gives that.
func (r *Runner) readSource(in *Input, accounts []hostaccounts.Account) error {
	if _, ok := r.accounts.(websiteCopier); !ok {
		return refuse(ErrUnavailable, "The Panel helper cannot copy a website, so no test copy was started. Update sifruno-broker to the panel's version, then try again.")
	}
	i := slices.IndexFunc(accounts, func(a hostaccounts.Account) bool { return a.ID == in.Copy.AccountID })
	listed := slices.ContainsFunc(r.store.sites(), func(j Job) bool { return j.Result.AccountID == in.Copy.AccountID })
	if i < 0 || !listed {
		return refuse(ErrConflict, "The website to copy is no longer on this server, so no test copy was started. Reload the page.")
	}
	a := accounts[i]
	switch {
	case a.Revision != in.Copy.ExpectedRevision:
		return refuse(ErrConflict, "%s changed after the page loaded it, so no test copy was started. Reload the page, then try again.", a.Domain)
	case a.State != "active":
		return refuse(ErrConflict, "%s is suspended or waits for a check, so no test copy was started. Resume it first, then try again.", a.Domain)
	case a.Web.PHPVersion == "" || a.Web.QuotaMiB <= 0 || !slices.Contains(olsweb.PHPVersions, a.Web.PHPVersion):
		return refuse(ErrConflict, "The Panel helper did not say which PHP version and disk limit %s has, so no test copy was started. Try again in a minute.", a.Domain)
	}
	names := []string{a.Domain}
	if a.SiteDomains != nil {
		names = append(names, a.SiteDomains.Aliases...)
	}
	for _, name := range names {
		if name != in.Domain && strings.TrimPrefix(name, "www.") == strings.TrimPrefix(in.Domain, "www.") {
			return &Refusal{Reason: ErrConflict, Field: "domain", Detail: fmt.Sprintf("%s and %s are one address, which the website has already. Use another domain for the test copy, such as test.%s.", in.Domain, name, strings.TrimPrefix(name, "www."))}
		}
	}
	if wait := r.restLeft(a.ID); wait > 0 {
		return refuse(ErrConflict, "The last test copy of %s failed a moment ago, so no new one was started yet: a copy holds the server's only place for new websites while it runs. Open that job to see what went wrong and put it right, then try again after %s.", a.Domain, minutesText(wait))
	}
	in.Copy.account = a
	in.PHPVersion = a.Web.PHPVersion
	if in.Plan == nil {
		// At least what a new website gets.
		in.QuotaMiB = max(a.Web.QuotaMiB, quotaMiB)
	}
	return nil
}

func (j *run) copying() bool { return j.job.CopyOf != nil }

// copyEnded notes how a copy of the website source ended: one that failed
// keeps the next one waiting for copyRest, one that succeeded lets it start.
func (r *Runner) copyEnded(source string, failed bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.resting == nil {
		r.resting = map[string]time.Time{}
	}
	if !failed || r.copyRest <= 0 {
		delete(r.resting, source)
		return
	}
	r.resting[source] = time.Now().Add(r.copyRest)
}

// restLeft is how long another copy of the website source still waits.
func (r *Runner) restLeft(source string) time.Duration {
	r.mu.Lock()
	defer r.mu.Unlock()
	left := time.Until(r.resting[source])
	if left <= 0 {
		delete(r.resting, source)
		return 0
	}
	return left
}

// hoursText is a limit in whole hours.
func hoursText(d time.Duration) string {
	if n := int(d / time.Hour); n != 1 {
		return fmt.Sprintf("%d hours", n)
	}
	return "an hour"
}

// minutesText is a wait in whole minutes, rounded up.
func minutesText(d time.Duration) string {
	n := int((d + time.Minute - 1) / time.Minute)
	if n <= 1 {
		return "a minute"
	}
	return fmt.Sprintf("%d minutes", n)
}

// words puts a text that is written for a new website into words for a
// copy.
func (j *run) words(text string) string {
	if !j.copying() {
		return text
	}
	return strings.NewReplacer("create the website again", "make the test copy again", "Create the website again", "Make the test copy again").Replace(text)
}

// takeLimits gives the copy of a website that is on no plan that website's own
// limits, where they are not what every new account gets.
func (j *run) takeLimits(ctx context.Context, a hostaccounts.Account) (string, *stepError) {
	source := j.in.Copy.account
	if source.Limits == (hostaccounts.AccountLimits{}) || source.Limits == a.Limits {
		return "", nil
	}
	failed := &stepError{why: "The hosting account was made, but the limits of " + source.Domain + " could not be put on it.", next: "Make the test copy again. If it happens again, check the Panel helper's log (journalctl -u sifruno-broker)."}
	broker, ok := j.runner.accounts.(planSetter)
	if !ok {
		failed.technical = "no plan operation"
		return "", failed
	}
	changed, err := broker.SetPlan(ctx, a.ID, hostaccounts.PlanInput{Plan: "default", Limits: source.Limits, ExpectedRevision: j.revision, Reason: copyReason(source.Domain)}, j.actor)
	if err != nil {
		failed.technical = j.technical(err)
		return "", failed
	}
	j.revision = changed.Revision
	return " with the limits of " + source.Domain, nil
}

// stepWait is the least time a step gets.
func (j *run) stepWait(step string) time.Duration {
	if j.copying() {
		switch step {
		case StepAccount:
			return copyCheckWait
		case StepWordPress:
			return copyWait
		case StepDatabase:
			return time.Minute
		}
	}
	return j.runner.waits[step]
}

// checkCopied asks the broker whether the source can be copied. It comes
// before the account is made, so a website that cannot be copied leaves
// nothing.
func (j *run) checkCopied(ctx context.Context) *stepError {
	i := j.index(StepAccount)
	source := j.in.Copy.account
	j.progress(i, "Checking whether "+source.Domain+" can be copied, and how much room that takes.")
	broker := j.runner.accounts.(websiteCopier)
	revision, failure := j.sourceRevision(ctx)
	if failure != nil {
		return failure
	}
	check, err := broker.CheckWordPressCopy(ctx, source.ID, hostaccounts.WordPressCopyCheckInput{ExpectedRevision: revision}, j.actor)
	if errors.Is(err, hostaccounts.ErrNotFound) {
		// The website was there a moment ago: it is the operation that is not.
		return &stepError{why: "The Panel helper on this server is older than the panel and cannot copy a website.", next: "Update the Panel helper (sifruno-broker) to the panel's release, then make the test copy again.", technical: j.technical(err)}
	}
	if err != nil {
		return j.copyFailure(err)
	}
	// The broker measured with the source's disk limit; the copy's can be the
	// plan's, which the source's was raised above.
	if limit := uint64(j.in.QuotaMiB) << 20; check.FilesBytes > limit {
		return j.copyFailure(&hostaccounts.WordPressCopyError{Reason: hostaccounts.CopyPlanSpace, Need: check.FilesBytes, Free: limit})
	}
	j.copySize = bytesText(check.FilesBytes) + " of files and a database of " + bytesText(check.DatabaseBytes)
	j.progress(i, source.Domain+" can be copied: "+j.copySize+". Creating the hosting account.")
	return nil
}

// sourceRevision reads the source's revision as it is now: saving a setting of
// the website while its copy is made is no reason to stop.
func (j *run) sourceRevision(ctx context.Context) (uint64, *stepError) {
	source := j.in.Copy.account
	items, err := j.runner.accounts.List(ctx)
	if err != nil {
		return 0, j.brokerFailure(err)
	}
	i := slices.IndexFunc(items, func(a hostaccounts.Account) bool { return a.ID == source.ID })
	if i < 0 {
		return 0, &stepError{why: source.Domain + " was deleted while its test copy was being made.", next: "Nothing is left to copy."}
	}
	return items[i].Revision, nil
}

// copySource copies the source into the new website.
func (j *run) copySource(ctx context.Context) (string, *stepError) {
	source := j.in.Copy.account
	broker := j.runner.accounts.(websiteCopier)
	if failure := j.copyPHPSettings(ctx, broker); failure != nil {
		return "", failure
	}
	revision, failure := j.sourceRevision(ctx)
	if failure != nil {
		return "", failure
	}
	j.progress(j.index(StepWordPress), "Copying "+j.copySize+", then changing the addresses in the database. This can take a while. "+source.Domain+" stays up.")
	res, err := broker.CopyWordPress(ctx, j.accountID, hostaccounts.WordPressCopyInput{
		ExpectedRevision: j.revision, Source: source.ID, SourceRevision: revision, HTTPS: j.https,
		DBName: j.dbName, DBUser: j.dbName, DBPassword: j.dbPassword, Reason: copyReason(source.Domain),
	}, j.actor)
	j.dbPassword = ""
	if err != nil {
		return "", j.copyFailure(err)
	}
	j.revision, j.wpVersion = res.Revision, res.Version
	return copiedText(source.Domain, j.in.Domain, res), nil
}

// copyPHPSettings gives the copy the PHP limits of its source: those its page
// set, and those it came to this server with. One that the copy cannot have,
// such as more memory than its plan gives, is left at PHP's own.
func (j *run) copyPHPSettings(ctx context.Context, broker websiteCopier) *stepError {
	source := j.in.Copy.account
	view, err := broker.PHPSettings(ctx, source.ID)
	if err != nil {
		return j.brokerFailure(err)
	}
	in := hostaccounts.PHPSettingsInput{Reason: copyReason(source.Domain)}
	for _, name := range hostaccounts.PHPSettingNames {
		for _, s := range slices.Concat(view.Panel, view.Moved) {
			if s.Name == name {
				in.Settings = append(in.Settings, hostaccounts.PHPSettingInput{Name: name, Value: s.Value})
				break
			}
		}
	}
	if len(in.Settings) == 0 {
		return nil
	}
	own, err := broker.PHPSettings(ctx, j.accountID)
	if err != nil {
		return j.brokerFailure(err)
	}
	for {
		problems := hostaccounts.CheckPHPSettingsInput(in.Settings, own.MemoryMiB)
		if len(problems) == 0 {
			break
		}
		in.Settings = slices.Delete(in.Settings, problems[0].Index, problems[0].Index+1)
	}
	if len(in.Settings) == 0 {
		return nil
	}
	in.ExpectedRevision = j.revision
	account, err := broker.SetPHPSettings(ctx, j.accountID, in, j.actor)
	if err != nil {
		return j.brokerFailure(err)
	}
	j.revision = account.Revision
	return nil
}

// copiedText says what the copy changed, by name and number and never by
// value.
func copiedText(source, domain string, res hostaccounts.WordPressCopyResult) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Copied WordPress %s with its pages, pictures, plugins, themes and users.", res.Version)
	var changed []string
	for _, a := range res.Replaced {
		if a.Count > 0 {
			changed = append(changed, fmt.Sprintf("%s (%d)", a.Name, a.Count))
		}
	}
	if len(changed) > 0 {
		fmt.Fprintf(&b, " Addresses changed to %s in the database, with how many places had each: %s.", domain, strings.Join(changed, ", "))
	}
	if res.Unread {
		b.WriteString(" Some files were left out: the website's own user may not read them.")
	}
	if res.Rules {
		fmt.Fprintf(&b, " A rule in .htaccess that is for the address of %s also acts on the copy: look at public_html/.htaccess there.", source)
	}
	return b.String()
}

func copyReason(source string) string { return clip("Test copy of " + source) }
func copyUndoReason(source string) string {
	return clip("Test copy of " + source + ": removed after a later step failed")
}

// bytesText is a size as the panel writes one, rounded up.
func bytesText(n uint64) string {
	mib := (n + 1<<20 - 1) >> 20
	if mib >= 10<<10 {
		mib = (mib + 1023) &^ 1023
	} else if mib > 1024 && mib%1024 != 0 {
		return fmt.Sprintf("%.1f GB", float64(mib)/1024)
	}
	return plans.SizeText(int64(mib))
}

// copyFailure explains why the broker made no copy. What is the website's own
// is kept for the reseller that has it too; what is the server's is not.
func (j *run) copyFailure(err error) *stepError {
	var failed *hostaccounts.WordPressCopyError
	if !errors.As(err, &failed) {
		return j.brokerFailure(err)
	}
	w, owners := copyWhy(failed, j.in.Copy.account.Domain)
	if owners {
		own := *w
		own.Next = strings.ReplaceAll(own.Next, "Open Technical details for the error. ", "")
		j.job.CopyOf.owner = &own
	}
	technical := failed.Reason
	if failed.Detail != "" {
		technical += ": " + failed.Detail
	}
	return &stepError{why: w.Why, next: w.Next, technical: scrub(technical, j.secrets...)}
}

// copyWhy is a refusal in plain words, and whether whoever has the website can
// do something about it.
func copyWhy(f *hostaccounts.WordPressCopyError, source string) (w *copyWords, owners bool) {
	say := func(why, next string) *copyWords { return &copyWords{why, next} }
	switch f.Reason {
	case hostaccounts.CopyNotWordPress:
		return say("There is no WordPress in public_html of "+source+", so there is nothing this can copy.", "Only a WordPress website can have a test copy. A WordPress in a folder below public_html cannot be copied yet."), true
	case hostaccounts.CopyConfig:
		return say("The wp-config.php of "+source+" is not a plain file in public_html, or works out its database settings or keys instead of naming them, so the copy cannot be given its own.", "Write the database settings and the keys into public_html/wp-config.php as plain text, as WordPress does, then make the test copy again."), true
	case hostaccounts.CopyMultisite:
		return say(source+" is a network of websites (WordPress multisite), and a network cannot be copied yet.", "Take a backup of the website before you try a change on it."), true
	case hostaccounts.CopyStart:
		return say("The WordPress of "+source+" stopped with an error when it was asked about itself.", "Open Technical details for the error. Put it right on "+source+", then make the test copy again."), true
	case hostaccounts.CopySlow:
		return say("The WordPress of "+source+" did not answer within a minute.", "Try again when the website is less busy."), true
	case hostaccounts.CopyPlace:
		return say("The plugins, themes or uploads of "+source+" are not in its public_html, or are behind a link, so a copy would share them with the website.", "Put them into wp-content, then make the test copy again."), true
	case hostaccounts.CopyDatabase:
		return say("The database that "+source+" uses is not one of its own on this server.", "Only a website whose own database is on this server can be copied. Check DB_NAME and DB_HOST in public_html/wp-config.php."), true
	case hostaccounts.CopyObjects:
		what := f.Detail
		if what == "" {
			what = "views, triggers, routines or events"
		}
		return say("The database of "+source+" has "+what+", which do not work in a copy.", "Remove them if the website does not need them, then make the test copy again."), true
	case hostaccounts.CopyContainer:
		return say("An app in a container answers for "+source+", not its WordPress.", "Only a website that the web server serves itself can be copied."), true
	case hostaccounts.CopyPasswords:
		return say("A folder of "+source+" asks for a password that came from the server the website was moved from, and the copy cannot ask for the same one.", "Protect the folder on the website's Protection page instead, then make the test copy again."), true
	case hostaccounts.CopyPlanSpace:
		return say("The files of "+source+" take "+bytesText(f.Need)+", and the copy's disk limit is "+bytesText(f.Free)+".", "Delete files the website does not need, such as old backups in wp-content, or put it on a plan with more disk. Then make the test copy again."), true
	case hostaccounts.CopyServerSpace:
		if f.Need == 0 {
			return say("The server's disk had too little room while the website was copied.", "Make room on the server, then make the test copy again."), false
		}
		return say("A copy needs "+bytesText(f.Need)+" free on the server while it is made, and "+bytesText(f.Free)+" can be used.", "Make room on the server, then make the test copy again."), false
	case hostaccounts.CopyNotEmpty:
		return say("The new website was not empty when the copy came to fill it.", "Make the test copy again."), false
	case hostaccounts.CopyClose:
		return say("The protected folders and blocked addresses of "+source+" could not be set on the copy, and it is not made open.", "Open Technical details for the reason, then make the test copy again."), false
	case hostaccounts.CopyDump, hostaccounts.CopyLoad:
		return say("The database of "+source+" could not be copied.", "Open Technical details for the database server's own words. Put the cause right, then make the test copy again."), false
	case hostaccounts.CopyFiles:
		return say("The files of "+source+" could not be copied.", "Open Technical details for the reason. Put it right, then make the test copy again."), false
	case hostaccounts.CopySettings:
		return say("The copy's own wp-config.php, or the plugin that holds its mail, could not be written.", "Make the test copy again."), false
	case hostaccounts.CopyAddresses:
		return say("The addresses in the copy's database could not be changed.", "Open Technical details for the reason. Put it right, then make the test copy again."), false
	case hostaccounts.CopySlowRun:
		what := "changing the addresses in its database"
		if f.Detail == "finish" {
			what = "closing it to search engines and holding its mail"
		}
		return say("The copy's WordPress took longer than "+minutesText(hostaccounts.WordPressCopyRunTimeout)+" "+what+", so the copy was stopped. That step runs the must-use plugins and wp-config.php of "+source+", and code there can keep it from ending; so can a very large table.",
			"Look in wp-content/mu-plugins and wp-config.php of "+source+" for code that waits or runs long, and empty large tables the website does not need, such as old logs. Then make the test copy again after a few minutes."), true
	case hostaccounts.CopySlowDump:
		return say("Reading the database of "+source+" stopped after "+minutesText(hostaccounts.WordPressCopyDumpStatement)+" on one table, so the copy was stopped: the website kept that table locked, or it took that long to read.",
			"Try again after a few minutes, when the website is less busy. If it stops again, look for a plugin or a job of "+source+" that keeps a table of its database locked."), true
	case hostaccounts.CopyTooLong:
		return say("Copying "+source+" took longer than "+hoursText(hostaccounts.WordPressCopyTimeout)+", the most a test copy may take, so it was stopped.",
			"Delete files the website does not need, such as old backups in wp-content, or try when the server is less busy. Then make the test copy again after a few minutes."), false
	case hostaccounts.CopyCheck:
		return say("The copy was made, but its WordPress did not answer as the copy: with its own address and database, closed to search engines and with its mail held.", "Open Technical details for what it answered. A plugin in wp-content/mu-plugins or code in wp-config.php can be the cause."), true
	default:
		return say("The web server could not take the copy's files and rules.", "Open Technical details for the reason. Put it right, then make the test copy again."), false
	}
}

// askingFor saves the user name an account is about to be made with. A panel
// that stops before it learns the account's ID finds it by that.
func (j *run) askingFor(username string) {
	if j.copying() {
		j.job.CopyOf.made = &copyMade{Username: username, Asked: timestamp(time.Now())}
		j.touch()
	}
}

func (j *run) gotAccount() {
	if j.copying() {
		j.job.CopyOf.made.AccountID = j.accountID
		j.touch()
	}
}

// notMade forgets the name again after the broker said no. Anything else, such
// as no answer, leaves open whether the account was made.
func (j *run) notMade(err error) {
	said := []error{hostaccounts.ErrConflict, hostaccounts.ErrInvalid, hostaccounts.ErrMailHostName}
	if j.copying() && slices.ContainsFunc(said, func(no error) bool { return errors.Is(err, no) }) {
		j.job.CopyOf.made = nil
	}
}

// clearCopy takes away what a copy that did not finish made, and reports what
// it could not. It waits for a Panel helper that is starting again.
func (j *run) clearCopy() (left, notes []string) {
	made := j.job.CopyOf.made
	if made == nil {
		return nil, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), j.runner.copyClear)
	defer cancel()
	what := "the hosting account " + made.Username
	items, err := j.runner.accounts.List(ctx)
	for err != nil {
		select {
		case <-ctx.Done():
			return []string{what}, []string{"undo: " + j.technical(err)}
		case <-time.After(j.runner.copyPoll):
		}
		items, err = j.runner.accounts.List(ctx)
	}
	if j.accountID == "" {
		a, found := j.unnamedAccount(items)
		if !found {
			if asked, e := time.Parse(timestampStyle, made.Asked); e == nil && time.Since(asked) < makingLimit {
				return []string{what}, []string{"undo account: the Panel helper may still be making it"}
			}
			j.job.CopyOf.made = nil
			return nil, nil
		}
		j.accountID, j.revision = a.ID, a.Revision
		made.AccountID = a.ID
	}
	if left, notes = j.undo(); len(left) == 0 {
		j.job.CopyOf.made = nil
	}
	return left, notes
}

// unnamedAccount finds the account this job asked for and never learnt the ID
// of: the user name and the domain are the job's, both were free when it
// asked, it is not older than the job, and no other job made it.
func (j *run) unnamedAccount(items []hostaccounts.Account) (hostaccounts.Account, bool) {
	began, err := time.Parse(timestampStyle, j.job.CreatedAt)
	if err != nil {
		return hostaccounts.Account{}, false
	}
	sites := j.runner.store.sites()
	for _, a := range items {
		if a.Username == j.job.CopyOf.made.Username && a.Domain == j.job.Domain && !a.CreatedAt.Before(began) &&
			!slices.ContainsFunc(sites, func(other Job) bool { return other.Result.AccountID == a.ID }) {
			return a, true
		}
	}
	return hostaccounts.Account{}, false
}

// deleteMade deletes the account the job made, at its current revision: a step
// that timed out may have changed it after the job last saw it. If the list
// cannot be read, the newest revision the job saw is the best guess. A copy
// asks again while the broker is starting or still ending the step that was
// stopped.
func (j *run) deleteMade(ctx context.Context) (gone bool, err error) {
	_, reason := j.reasons()
	for {
		revision := j.revision
		if items, err := j.runner.accounts.List(ctx); err == nil {
			i := slices.IndexFunc(items, func(a hostaccounts.Account) bool { return a.ID == j.accountID })
			if i < 0 {
				return true, nil
			}
			revision = items[i].Revision
		}
		_, err = j.runner.accounts.Delete(ctx, j.accountID, hostaccounts.DeleteInput{ExpectedRevision: revision, Reason: reason}, j.actor)
		switch {
		case errors.Is(err, hostaccounts.ErrNotFound):
			return true, nil
		case err == nil || !j.copying():
			return false, err
		case !slices.ContainsFunc([]error{hostaccounts.ErrUnavailable, hostaccounts.ErrConflict, hostaccounts.ErrDeleteBusy, hostaccounts.ErrDeleteStopped}, func(e error) bool { return errors.Is(err, e) }):
			return false, err
		}
		select {
		case <-ctx.Done():
			return false, err
		case <-time.After(j.runner.copyPoll):
		}
	}
}

// Texts of a copy the panel stopped in the middle of.
const (
	copyRestartWhat = "The panel restarted while this test copy was being made."
	copyRestartWhy  = "The panel stopped before the copy was finished, and half a copy is of no use."
	copyClearing    = "The panel is taking away what it had made, which can take a few minutes. Then make the test copy again."
	copyRemoved     = "What it had made is removed. "
	copyCleared     = copyRemoved + "Make the test copy again."
	copyStill       = ". The panel goes on trying to remove that by itself. "
	copyRestartOld  = "The record of this job is more than a day old, so nothing was removed by itself. Look under Hosting accounts for what was left, then make the test copy again."
)

// interruptedCopy puts a copy the panel stopped in the middle of into words of
// its own. was is when the job was last saved.
func interruptedCopy(j Job, was string, now time.Time) Job {
	for i := range j.Steps {
		if j.Steps[i].Message == restartWhat {
			j.Steps[i].Message = copyRestartWhat
		}
	}
	e := &Failure{Step: j.Error.Step, What: copyRestartWhat, Why: copyRestartWhy, Next: copyClearing, Technical: "job was running when the panel stopped"}
	j.Error = e
	if j.CopyOf.made == nil {
		e.Next = copyCleared
	} else if at, err := time.Parse(timestampStyle, was); err != nil || now.Sub(at) > copyRecordLimit {
		e.Next = copyRestartOld
		e.Technical += "; its hosting account was " + j.CopyOf.made.Username
		j.CopyOf.made = nil
	}
	return j
}

// unfinishedCopy reports whether the job made a part of a copy that is still to
// be taken away.
func (j Job) unfinishedCopy() bool {
	return j.CopyOf != nil && j.CopyOf.made != nil && j.State == StateFailed
}

// ClearCopies takes away, in the background, what copies that did not finish
// left on the server, and tries again until it is gone. The panel calls it when
// it starts; a job that could not clear up after itself does too.
func (r *Runner) ClearCopies() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.clearing {
		return
	}
	r.clearing = true
	go func() {
		for wait := r.copyPoll; ; wait = min(wait*2, 15*time.Minute) {
			if !r.clearCopiesOnce() {
				return
			}
			time.Sleep(wait)
		}
	}()
}

// clearCopiesOnce tries each once and reports whether any is left. With none
// left it also says that the clearing ended, so that the next ClearCopies
// starts it again.
func (r *Runner) clearCopiesOnce() bool {
	for _, job := range r.store.pick(maxJobs, Job.unfinishedCopy) {
		r.clearCopyOf(job)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	more := len(r.store.pick(1, Job.unfinishedCopy)) > 0
	r.clearing = more
	return more
}

func (r *Runner) clearCopyOf(job Job) {
	r.removing.Lock()
	defer r.removing.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	items, err := r.accounts.List(ctx)
	if err != nil {
		return
	}
	made := job.CopyOf.made
	j := &run{runner: r, job: job, in: Input{Kind: KindWordPress, Domain: job.Domain, Copy: &Copy{AccountID: job.CopyOf.AccountID, account: hostaccounts.Account{ID: job.CopyOf.AccountID, Domain: job.CopyOf.Domain}}}, actor: job.Actor, accountID: made.AccountID}
	j.job.Username = made.Username
	name := dbhost.PrefixedName(made.Username, strings.TrimPrefix(dbSuffix, "_"))
	users, err := r.databases.AllUsers(ctx)
	if err != nil {
		return
	}
	databases, err := r.databases.AllDatabases(ctx)
	if err != nil {
		return
	}
	j.dbName = name
	// The job checked that the name was free before it took it, so what the
	// registry lists under it is the job's; unless the account is gone and a
	// later one has its name.
	later := made.AccountID != "" && slices.ContainsFunc(items, func(a hostaccounts.Account) bool { return a.Username == made.Username && a.ID != made.AccountID })
	j.userCreated = !later && slices.ContainsFunc(users, func(u dbhost.User) bool { return u.Name == name && u.Owner == made.Username })
	j.dbCreated = !later && slices.ContainsFunc(databases, func(d dbhost.Database) bool { return d.Name == name && d.Owner == made.Username })
	left, notes := j.clearCopy()
	if len(left) > 0 {
		fmt.Fprintf(logOutput, "website job %s: what the unfinished test copy %s left is still there, and is tried again: %s (%s)\n", job.ID, job.Domain, strings.Join(left, ", "), strings.Join(notes, "; "))
		return
	}
	next := copyCleared
	if _, rest, ok := strings.Cut(job.Error.Next, copyStill); ok {
		next = copyRemoved + rest
	}
	// A server that stopped between making the database and listing it has one
	// that no account owns, which the panel does not drop by its name alone.
	if stray, err := r.databases.ServerHas(ctx, "database", name); err == nil && stray && !later {
		next = "The account is removed. The database server still has a database named " + name + " that the panel does not list: remove it by hand. Then make the test copy again."
	}
	j.job.Error.Next = next
	j.touch()
}

// waitText says what else is being made, for a start that is refused.
func (r *Runner) waitText() string {
	for _, id := range r.running {
		if j, ok := r.store.Get(id); ok && j.CopyOf != nil {
			return "A test copy of a website is being made right now, which can take a while for a large one. Wait for it to finish, then try again."
		}
	}
	return "Another website is being created right now. Wait for it to finish, then try again."
}
