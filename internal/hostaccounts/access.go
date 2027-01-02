package hostaccounts

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	bolt "go.etcd.io/bbolt"
	"sifruno/internal/htaccess"
	"sifruno/internal/olsweb"
	"sifruno/internal/sitefiles"
)

// Every website applies the access rules its plugins ship in .htaccess, as
// a moved website does (folders.go). OpenLiteSpeed takes only rewrite rules
// from .htaccess, so without this only a moved website applies the access
// rules a plugin's .htaccess ships (Akismet's, for one).
//
// Root reads none of the tenant's files for it. The site helper
// (sitefiles, OpAccess) reads the website's public_html as the website's
// own user, in the account's slice, and answers htaccess.LiveRules, which
// is the move's converter (ConvertSite) applied file by file. Its answer is
// the tenant's data: checkedAccess maps each rule to the folder olsweb
// renders and keeps it only if olsweb's own checks pass. webSites renders
// the rules after a moved site's own folders (accessFolders), which stay
// exactly as the move made them, and only while the site uses the
// public_html they were read from.
//
// A website's rules are checked:
//   - at every restart of the .htaccess watcher (htaccess_watch.go): every
//     live website that is not being filled from its test copy
//     (store_wordpress_live.go), outside the store lock, then the site list is
//     installed under it (reloadForHtaccess). The watcher's first restart,
//     one quiet period after the broker starts, checks the websites made
//     before this release;
//   - when a WordPress install ends, so a website the New website wizard
//     made has its plugins' rules before the install answers
//     (refreshAfterInstall).
//
// What each check found is kept in accessBucket, so the config the broker
// renders before its first check after a start keeps the rules in force
// when it stopped. It is the state of the tenant's files, not an operation
// on the account: nothing is journaled and the revision stays.

var accessBucket = []byte("hostbroker-access-v1")

// accessCheckTimeout bounds one website's check, the helper's scan of its
// public_html; a check that does not finish keeps the rules the site had.
const accessCheckTimeout = 30 * time.Second

// afterInstallWait is the longest an install's answer waits for the check of
// the new site: the panel waits a minute or more longer than the install's
// own limit, and a check that takes longer finishes after the answer.
const afterInstallWait = 45 * time.Second

// maxAccessNotes bounds the notes kept for one website: what LiveRules
// reports and the rules checkedAccess leaves out.
const maxAccessNotes = htaccess.MaxLiveRefused + htaccess.MaxLiveRules

// siteAccess is what the last check of a website's .htaccess files found:
// the rules it applies, each naming its file, and why other files' access
// rules are not applied. Public is the public_html the check read;
// ChangedAt is when the rules or the notes last changed. checked is when
// the check started, so an older check never replaces a newer one (kept in
// memory only: after a start any check is newer).
type siteAccess struct {
	Public    fileIdentity          `json:"public"`
	Rules     []htaccess.FolderRule `json:"rules"`
	Notes     []AccessNote          `json:"notes"`
	ChangedAt time.Time             `json:"changed_at"`
	checked   time.Time
}

// AccessNote is one .htaccess whose access rules the website does not
// apply, or a part of the site the check did not read (File empty), with
// the reason. File is the path from the home; Line and Directive, when
// set, are the line that decided it.
type AccessNote struct {
	File      string `json:"file,omitempty"`
	Line      int    `json:"line,omitempty"`
	Directive string `json:"directive,omitempty"`
	Reason    string `json:"reason"`
}

// SiteAccessRules is what a website's .htaccess files give it now: the
// rules it applies beside a moved site's own folders, in the form a move
// reports them, and the files whose access rules it does not apply.
// ChangedAt is when that last changed; zero when no check has read the
// site's current public_html.
type SiteAccessRules struct {
	ChangedAt  time.Time         `json:"changed_at"`
	Applied    []MigrationFolder `json:"applied"`
	NotApplied []AccessNote      `json:"not_applied"`
}

// AccessRulesService reads a website's access rules from its .htaccess
// files.
type AccessRulesService interface {
	SiteAccessRules(ctx context.Context, id string) (SiteAccessRules, error)
}

// maxAccessRulesResponseBytes bounds the read's answer: up to 32 applied
// rules with up to 64 networks or names each, and maxAccessNotes notes of
// up to about 2 KiB.
const maxAccessRulesResponseBytes = 1 << 20

// SiteAccessRules reads what a website's .htaccess files give it now.
func (c *client) SiteAccessRules(ctx context.Context, id string) (SiteAccessRules, error) {
	if !idPattern.MatchString(id) {
		return SiteAccessRules{}, ErrInvalid
	}
	var out SiteAccessRules
	err := c.requestBounded(ctx, "GET", "/v1/accounts/"+id+"/access-rules", nil, &out, maxAccessRulesResponseBytes)
	return out, err
}

// accessNote is a refusal as a note: the file named from the home, and a
// reason the panel can show.
func accessNote(r htaccess.FileRefusal) AccessNote {
	n := AccessNote{Line: r.Line, Directive: strings.TrimSpace(r.Directive), Reason: strings.TrimSpace(r.Reason)}
	if r.File != "" {
		n.File = "public_html/" + r.File
	}
	if !validText(n.Reason, 1024) {
		n.Reason = "rules this server does not convert"
	}
	if n.Directive != "" && !validText(n.Directive, 256) {
		n.Directive = ""
	}
	return n
}

// validNote checks a stored note.
func validNote(n AccessNote) bool {
	return validText(n.Reason, 1024) && n.Line >= 0 && len(n.File) <= sitefiles.MaxPathBytes+len("public_html/") &&
		(n.File == "" || validText(n.File, sitefiles.MaxPathBytes+len("public_html/")) && strings.HasPrefix(n.File, "public_html/")) &&
		(n.Directive == "" || validText(n.Directive, 256))
}

// accessFolders adds a website's checked rules to the folders recorded for
// it (a moved site's), as webSites renders them. A rule at the path of a
// recorded folder is left out: the move carried that folder, which stays
// as the move made it. Every other rule is added in path order while the
// whole list still passes olsweb.CheckFolders, which also keeps each
// recorded password folder at its place (its user file is named by it);
// added and skipped list the rules that went in and those that did not.
// A rule with a password is always skipped (htaccess.LiveRules). own is how
// many folders the site's page protects, which count against the same bound:
// one can be added only while the rules that are there fit beside it, and a
// rule that comes later finds the room that is left.
func accessFolders(site string, recorded []olsweb.Folder, rules []htaccess.FolderRule, own int) (folders []olsweb.Folder, added, skipped []htaccess.FolderRule) {
	folders = slices.Clone(recorded)
	for _, rule := range rules {
		if slices.ContainsFunc(recorded, func(f olsweb.Folder) bool { return f.Path == rule.Path }) {
			continue
		}
		if rule.Realm != nil {
			skipped = append(skipped, rule)
			continue
		}
		mapped, _ := protectionFolders(site, []htaccess.FolderRule{rule})
		at, _ := slices.BinarySearchFunc(folders, rule.Path, func(f olsweb.Folder, path string) int { return strings.Compare(f.Path, path) })
		next := slices.Insert(slices.Clone(folders), at, mapped[0])
		if len(next)+own > olsweb.MaxFoldersPerSite || olsweb.CheckFolders(site, next) != nil {
			skipped = append(skipped, rule)
			continue
		}
		folders = next
		added = append(added, rule)
	}
	return folders, added, skipped
}

// checkedAccess turns the helper's answer for a website into what the
// broker keeps: each rule that olsweb's checks accept beside the ones
// before it, and a note for every other rule and every refusal.
func checkedAccess(site string, public fileIdentity, live htaccess.LiveConversion) siteAccess {
	entry := siteAccess{Public: public, Rules: []htaccess.FolderRule{}, Notes: []AccessNote{}}
	for _, r := range live.Refused {
		entry.Notes = append(entry.Notes, accessNote(r))
	}
	_, added, skipped := accessFolders(site, nil, live.Rules, 0)
	entry.Rules = append(entry.Rules, added...)
	for _, rule := range skipped {
		entry.Notes = append(entry.Notes, accessNote(htaccess.FileRefusal{File: rule.File, Reason: "access rules this server's web server configuration cannot carry"}))
	}
	if len(entry.Notes) > maxAccessNotes {
		entry.Notes = entry.Notes[:maxAccessNotes]
	}
	return entry
}

// sameAccess reports two checks that found the same: the same public_html,
// rules and notes.
func sameAccess(a, b siteAccess) bool {
	a.ChangedAt, b.ChangedAt = time.Time{}, time.Time{}
	x, e1 := json.Marshal(a)
	y, e2 := json.Marshal(b)
	return e1 == nil && e2 == nil && bytes.Equal(x, y)
}

// errAnswerTooLong stops a helper whose answer is longer than any it gives.
var errAnswerTooLong = errors.New("the site helper's answer is too long")

// answerBuffer keeps at most limit bytes of a helper's output; more is an
// error, which fails the run.
type answerBuffer struct {
	b     []byte
	limit int
}

func (w *answerBuffer) Write(p []byte) (int, error) {
	if len(w.b)+len(p) > w.limit {
		return 0, errAnswerTooLong
	}
	w.b = append(w.b, p...)
	return len(p), nil
}

// checkAccess runs the site helper's check of a live website's
// public_html, as the website's own user, and checks its answer. The
// public_html must be the one recorded for the site (VerifySiteFiles): a
// folder its tenant put in its place is checked once the site uses it.
func (s *store) checkAccess(ctx context.Context, r record) (siteAccess, error) {
	if s.native.VerifySiteFiles(r) != nil {
		return siteAccess{}, ErrConflict
	}
	req := sitefiles.Request{Op: sitefiles.OpAccess, Path: "public_html"}
	line, err := sitefiles.EncodeLine(req)
	if err != nil {
		return siteAccess{}, ErrInvalid
	}
	started := time.Now()
	run, cancel := context.WithTimeout(ctx, accessCheckTimeout)
	defer cancel()
	out := &answerBuffer{limit: sitefiles.MaxAnswerLine + 1}
	if s.native.RunFiles(run, r, bytes.NewReader(line), out) != nil {
		return siteAccess{}, ErrUnavailable
	}
	answerLine, err := sitefiles.ReadLine(bufio.NewReader(bytes.NewReader(out.b)), sitefiles.MaxAnswerLine)
	if err != nil {
		return siteAccess{}, ErrUnavailable
	}
	a, err := sitefiles.ParseAnswer(req, answerLine)
	if err != nil || a.Error != "" {
		return siteAccess{}, ErrUnavailable
	}
	entry := checkedAccess(siteName(r.Account.ID), r.Ownership.Public, *a.Access)
	entry.checked = started
	return entry, nil
}

// accessTargets lists the websites a restart checks: every live, active
// one. Like every restart it is refused while any operation is unfinished,
// before anything is checked.
func (s *store) accessTargets() ([]record, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.web == nil || s.healthy() != nil {
		return nil, ErrUnavailable
	}
	items, err := s.records()
	if err != nil {
		return nil, err
	}
	var out []record
	for _, r := range items {
		if r.Pending != nil {
			return nil, errHoldsEveryChange
		}
		// A website that is being filled from its test copy, or stopped
		// halfway, has half of each one's .htaccess files: it keeps the rules
		// it was closed with until it is whole.
		if _, served := servedWeb(r); served && r.Account.State == "active" && !s.liveFilling[r.Account.ID] {
			out = append(out, r)
		}
	}
	return out, nil
}

// reloadForHtaccess is the .htaccess watcher's restart: it checks every
// live website's .htaccess files again, one website at a time and outside
// the store lock, then installs the site list with what the checks found
// and restarts the web server gracefully, as reloadWebServer does, which
// also makes OpenLiteSpeed read the changed .htaccess files' rewrite rules.
// A website whose check fails keeps the rules it had.
func (s *store) reloadForHtaccess(ctx context.Context) error {
	s.followLiveFilling(ctx)
	live, err := s.accessTargets()
	if err != nil {
		return err
	}
	found := map[string]siteAccess{}
	for _, r := range live {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if entry, err := s.checkAccess(ctx, r); err == nil {
			found[r.Account.ID] = entry
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	// One that was closed for its copy while it was checked.
	maps.DeleteFunc(found, func(id string, _ siteAccess) bool { return s.liveFilling[id] })
	return s.installAccess(ctx, found, true)
}

// refreshAccess checks one website again and installs the site list if its
// rules changed. It is best effort: the watcher's next restart checks the
// site again in any case.
func (s *store) refreshAccess(r record) {
	ctx := context.Background()
	entry, err := s.checkAccess(ctx, r)
	if err == nil {
		s.mu.Lock()
		err = s.installAccess(ctx, map[string]siteAccess{r.Account.ID: entry}, false)
		s.mu.Unlock()
	}
	if err != nil {
		logRecovery("access", r, "check after the WordPress install", err)
	}
}

// refreshAfterInstall is refreshAccess after an install or an update that may
// take up to limit, whose files hold .htaccess files. The answer waits for it
// at most afterInstallWait; a check that takes longer finishes after it.
func (s *store) refreshAfterInstall(r record, started time.Time, limit time.Duration) {
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.refreshAccess(r)
	}()
	wait := min(afterInstallWait, time.Until(started.Add(limit+30*time.Second)))
	timer := time.NewTimer(max(wait, 0))
	defer timer.Stop()
	select {
	case <-done:
	case <-timer.C:
	}
}

// installAccess, with the store lock held, takes what the checks found
// for the websites in found and installs the site list with it, as every
// web change installs it: only while no operation is unfinished, under the
// web operation's limit, tested, then loaded. A check of a public_html the
// site no longer uses is dropped, and the rules of a website that is gone
// with it. With restart, the list is installed even when no rule changed:
// the .htaccess watcher's restart. If the config test refuses the list
// with the new rules, the rules in force before stay, and a restart is
// installed with them.
func (s *store) installAccess(ctx context.Context, found map[string]siteAccess, restart bool) error {
	if s.web == nil || s.healthy() != nil {
		return ErrUnavailable
	}
	items, err := s.records()
	if err != nil {
		return err
	}
	for _, r := range items {
		if r.Pending != nil {
			return errHoldsEveryChange
		}
	}
	if items, err = s.mutationReady(ctx); err != nil {
		return err
	}
	next := map[string]siteAccess{}
	changed := map[string]bool{}
	now := time.Now().UTC()
	for _, r := range items {
		id := r.Account.ID
		old, had := s.access[id]
		entry, checked := found[id]
		switch {
		// A check that started before the one in force came second: the
		// two ran at once (a restart's and an install's).
		case checked && entry.Public == r.Ownership.Public && !(had && old.checked.After(entry.checked)):
			entry.ChangedAt = now
			if had && sameAccess(old, entry) {
				entry.ChangedAt = old.ChangedAt
			} else {
				changed[id] = true
			}
			next[id] = entry
		case had:
			next[id] = old
		}
	}
	gone := map[string]bool{}
	for id := range s.access {
		if _, ok := next[id]; !ok {
			gone[id] = true
		}
	}
	if len(changed) == 0 && !restart {
		s.access = next
		return s.keepAccess(next, gone)
	}
	err = s.applyAccess(ctx, items, next)
	if errors.Is(err, ErrWebRejected) && len(changed) > 0 {
		logAccessRefused()
		next, err = s.applyEach(ctx, items, next, changed, restart)
	}
	if err != nil {
		return err
	}
	s.access = next
	for id := range changed {
		gone[id] = true
	}
	return s.keepAccess(next, gone)
}

// applyEach runs after the config test refused the site list with every
// changed website's new rules (ApplySites put the old files back). It tries
// each changed website's new rules alone on top of the rules in force, by
// account ID, so that one website's refused rules hold up no other's. It
// answers the rules it installed and drops from changed the websites whose
// new rules stay refused, which keep the rules they had. With restart, the
// list is installed at least once.
func (s *store) applyEach(ctx context.Context, items []record, next map[string]siteAccess, changed map[string]bool, restart bool) (map[string]siteAccess, error) {
	base := map[string]siteAccess{}
	for id, entry := range next {
		if !changed[id] {
			base[id] = entry
		} else if old, ok := s.access[id]; ok {
			base[id] = old
		}
	}
	installed := false
	for _, id := range slices.Sorted(maps.Keys(changed)) {
		try := maps.Clone(base)
		try[id] = next[id]
		switch err := s.applyAccess(ctx, items, try); {
		case err == nil:
			base, installed = try, true
		case errors.Is(err, ErrWebRejected):
			delete(changed, id)
		default:
			return nil, err
		}
	}
	switch {
	case installed:
		return base, nil
	case restart:
		return base, s.applyAccess(ctx, items, base)
	}
	return nil, ErrWebRejected
}

// applyAccess installs every live site with the given rules.
func (s *store) applyAccess(ctx context.Context, items []record, access map[string]siteAccess) error {
	applyCtx, cancel := webContext(ctx)
	defer cancel()
	return s.native.ApplySites(applyCtx, s.sites(items, "", access), s.tenantBroken(items, ""))
}

// keepAccess writes the checks of the named websites to accessBucket, or
// removes those of websites access no longer holds. The rules in force
// are already installed: a failure is logged, and the next check writes
// them again.
func (s *store) keepAccess(access map[string]siteAccess, ids map[string]bool) error {
	if len(ids) == 0 {
		return nil
	}
	err := s.db.Update(func(tx *bolt.Tx) error {
		b, err := tx.CreateBucketIfNotExists(accessBucket)
		if err != nil {
			return err
		}
		for id := range ids {
			entry, ok := access[id]
			if !ok {
				if err := b.Delete([]byte(id)); err != nil {
					return err
				}
				continue
			}
			raw, err := json.Marshal(entry)
			if err != nil {
				return err
			}
			if err := b.Put([]byte(id), raw); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		logRecovery("access", record{}, "keep the checked access rules", err)
	}
	return nil
}

// loadAccess reads the checks kept in accessBucket. An entry is used only
// as a check would have taken it: its rules pass checkedAccess again and
// its notes are bounded text; any other entry is left out, and the next
// check replaces it.
func loadAccess(tx *bolt.Tx) map[string]siteAccess {
	out := map[string]siteAccess{}
	b := tx.Bucket(accessBucket)
	if b == nil {
		return out
	}
	unread := 0
	_ = b.ForEach(func(k, v []byte) error {
		id := string(k)
		var entry siteAccess
		d := json.NewDecoder(bytes.NewReader(v))
		d.DisallowUnknownFields()
		if !idPattern.MatchString(id) || d.Decode(&entry) != nil || entry.Rules == nil || entry.Notes == nil || len(entry.Notes) > maxAccessNotes || !slices.EqualFunc(checkedAccess(siteName(id), entry.Public, htaccess.LiveConversion{Rules: entry.Rules}).Rules, entry.Rules, sameRule) || slices.ContainsFunc(entry.Notes, func(n AccessNote) bool { return !validNote(n) }) {
			unread++
			return nil
		}
		out[id] = entry
		return nil
	})
	if unread > 0 {
		recoveryLogMu.Lock()
		fmt.Fprintf(recoveryLog, "sifruno broker: htaccess: %d kept .htaccess access-rule checks could not be read; the next check replaces them\n", unread)
		recoveryLogMu.Unlock()
	}
	return out
}

func sameRule(a, b htaccess.FolderRule) bool {
	x, e1 := json.Marshal(a)
	y, e2 := json.Marshal(b)
	return e1 == nil && e2 == nil && bytes.Equal(x, y)
}

// logAccessRefused says that the config test refused the site list with
// the rules the last check found. It names no website: they come from
// tenants' files.
func logAccessRefused() {
	recoveryLogMu.Lock()
	defer recoveryLogMu.Unlock()
	fmt.Fprintln(recoveryLog, "sifruno broker: htaccess: the web server's config test refused the site list with the .htaccess access rules the last check found; the access rules in force before stay")
}

// siteAccessRules reads what a website's .htaccess files give it now.
func (s *store) siteAccessRules(ctx context.Context, id string) (SiteAccessRules, error) {
	if snapshotReentry(ctx, s) {
		return SiteAccessRules{}, ErrConflict
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if ctx == nil || !idPattern.MatchString(id) {
		return SiteAccessRules{}, ErrInvalid
	}
	if s.healthy() != nil {
		return SiteAccessRules{}, ErrUnavailable
	}
	if err := s.refreshed(ctx); err != nil {
		return SiteAccessRules{}, err
	}
	items, err := s.records()
	if err != nil {
		return SiteAccessRules{}, err
	}
	for _, r := range items {
		if r.Account.ID != id {
			continue
		}
		out := SiteAccessRules{Applied: []MigrationFolder{}, NotApplied: []AccessNote{}}
		entry, ok := s.access[id]
		if !ok || entry.Public != r.Ownership.Public {
			return out, nil
		}
		out.ChangedAt = entry.ChangedAt
		_, added, skipped := accessFolders(siteName(id), recordProtection(r).Folders, entry.Rules, len(recordOwnProtection(r).Folders))
		for _, rule := range added {
			out.Applied = append(out.Applied, MigrationFolder{File: "public_html/" + rule.File, Path: rule.Path, Rule: ruleText(rule)})
		}
		out.NotApplied = append(out.NotApplied, entry.Notes...)
		for _, rule := range skipped {
			out.NotApplied = append(out.NotApplied, accessNote(htaccess.FileRefusal{File: rule.File, Reason: "access rules that do not fit beside the protected folders this website brought when it moved here"}))
		}
		return out, nil
	}
	return SiteAccessRules{}, ErrNotFound
}
