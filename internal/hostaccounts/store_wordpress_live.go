package hostaccounts

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"sifruno/internal/htaccess"
	"sifruno/internal/sitefiles"
	"sifruno/internal/sitesource"

	bolt "go.etcd.io/bbolt"
)

// wordPressLivePlan is what the checks before a copy is put live found.
type wordPressLivePlan struct {
	live, copied   wordPressCopySource
	was            wordPressCopyFound // the live WordPress before
	host           string             // its address
	https          bool
	keep           []string // folders and files of the live website that stay
	leave          []string // names the copy's files go without
	uploads        string
	whole          uint64 // what the live public_html takes, all of it
	need           uint64
	updateDatabase bool
}

// aboutLive marks a refusal as one about the live website.
func aboutLive(err error) error {
	var failed *WordPressCopyError
	if errors.As(err, &failed) {
		about := *failed
		about.Live = true
		return &about
	}
	return err
}

// wordPressLiveStateOf runs the live or the copied WordPress once more.
func (s *store) wordPressLiveStateOf(ctx context.Context, r record) (wordPressCopyFound, error) {
	asking, cancel := context.WithTimeout(ctx, wordPressCopyAskTimeout)
	defer cancel()
	found, err := s.wordPressCopies.State(asking, r, nil)
	if err != nil && asking.Err() != nil && ctx.Err() == nil {
		return found, &WordPressCopyError{Reason: CopySlow}
	}
	return found, err
}

// planWordPressLive reads both websites as their own users and refuses what
// could not be put live whole. It changes nothing.
func (s *store) planWordPressLive(ctx context.Context, live, from record, filesOnly bool, names []string) (wordPressLivePlan, error) {
	var plan wordPressLivePlan
	refuse := func(reason, detail string, live bool) (wordPressLivePlan, error) {
		return wordPressLivePlan{}, &WordPressCopyError{Reason: reason, Detail: detail, Live: live}
	}
	var err error
	if plan.copied, err = s.wordPressCopySource(ctx, from, names); err != nil {
		return wordPressLivePlan{}, err
	}
	if plan.live, err = s.wordPressCopySource(ctx, live, names); err != nil {
		return wordPressLivePlan{}, aboutLive(err)
	}
	if _, err = sitesource.CloseWPConfig(plan.live.config); err != nil || sitesource.WPConfigIsFilling(plan.live.config) {
		return refuse(CopyConfig, "unread", true)
	}
	copied, err := s.wordPressLiveStateOf(ctx, from)
	if err != nil {
		return wordPressLivePlan{}, err
	}
	if plan.was, err = s.wordPressLiveStateOf(ctx, live); err != nil {
		return wordPressLivePlan{}, aboutLive(err)
	}
	known := false
	if plan.host, plan.https, known = wordPressLiveAddress(plan.was, plan.live.domains); !known {
		return refuse(CopyAddress, installDetail([]byte(strings.Join(plan.was.Addresses, " "))), true)
	}
	if plan.was.Held {
		plan.keep = append(plan.keep, wordPressCopyMailName)
	}
	files := plan.copied.files
	if filesOnly {
		mine, ok := wordPressLiveUploads(plan.was.Uploads, live.Account.PublicHTML)
		if !ok {
			return refuse(CopyPlace, "", true)
		}
		theirs, ok := wordPressLiveUploads(copied.Uploads, from.Account.PublicHTML)
		if !ok {
			return refuse(CopyPlace, "", false)
		}
		plan.uploads = mine
		plan.keep = append(plan.keep, mine)
		plan.leave = append(plan.leave, mine, theirs)
		if files, err = s.wordPressCopies.Held(ctx, from, plan.leave); err != nil {
			return wordPressLivePlan{}, err
		}
		if copied.DBCode < plan.was.DBVersion {
			return refuse(CopyOlder, "", false)
		}
		plan.updateDatabase = copied.DBCode != plan.was.DBVersion
		// What is in a folder that a link leads to would go with the rest.
		for _, at := range []struct {
			r      record
			folder string
		}{{live, mine}, {from, theirs}} {
			link, err := s.wordPressCopies.Linked(ctx, at.r, at.folder)
			if err != nil {
				return wordPressLivePlan{}, err
			}
			if link != "" {
				return refuse(CopyPlace, link, at.r.Account.ID == live.Account.ID)
			}
		}
	} else if copied.Prefix != plan.was.Prefix {
		return refuse(CopyPrefix, "", false)
	}
	need := wordPressCopyRoom{homes: files}
	if !filesOnly {
		// Beside the copy's: the live database as it was is kept to the end.
		need.databases = plan.copied.database + plan.live.database
		need.state = plan.live.database
	}
	for _, r := range []record{from, live} {
		folder, err := s.wordPressCopies.Locked(ctx, r)
		if err != nil {
			return wordPressLivePlan{}, err
		}
		if folder != "" {
			return refuse(CopyLocked, folder, r.Account.ID == live.Account.ID)
		}
	}
	if err = s.wordPressLiveFitsPlan(ctx, live, files, plan.keep); err != nil {
		return wordPressLivePlan{}, aboutLive(err)
	}
	// Going back must have room too: the backup's public_html, all of it, is
	// unpacked in the staging folder, which the copy's dump has left by then.
	if plan.whole, err = s.wordPressCopies.Whole(ctx, live); err != nil {
		return wordPressLivePlan{}, err
	}
	need.stage = plan.whole
	if !filesOnly {
		need.stage = max(plan.whole, plan.copied.database)
	}
	plan.need = need.total()
	if err = s.wordPressCopies.Fits(need); err != nil {
		return wordPressLivePlan{}, err
	}
	return plan, nil
}

// wordPressLiveFitsPlan counts as the disk does: all that the website's user has
// in the home stays but what Clear deletes, and the copy's files come. Found
// out halfway, the limit would leave the website closed.
func (s *store) wordPressLiveFitsPlan(ctx context.Context, live record, files uint64, keep []string) error {
	used, limit, err := s.diskLimit(ctx, live)
	if err != nil {
		return err
	}
	freed, err := s.wordPressCopies.Freed(ctx, live, keep)
	if err != nil {
		return err
	}
	stays := used - min(used, freed)
	if free := limit - min(limit, stays); files > free {
		return &WordPressCopyError{Reason: CopyPlanSpace, Need: files, Free: free}
	}
	return nil
}

// diskLimit is what a website's user has on the disk and may have, in bytes.
func (s *store) diskLimit(ctx context.Context, r record) (used, limit uint64, err error) {
	quotas, err := s.native.QuotaUsage(ctx, []int{r.Account.UID})
	q, known := quotas[r.Account.UID]
	if err != nil || !known || q.UsedKiB < 0 {
		return 0, 0, ErrUnavailable
	}
	limit = uint64(max(r.Web.QuotaMiB, 0)) << 20
	if q.HardKiB > 0 {
		limit = uint64(q.HardKiB) << 10
	}
	return uint64(q.UsedKiB) << 10, limit, nil
}

// beginWordPressLive holds both websites, each at the revision the caller saw,
// with no run of the file manager in either: one that began before goes on
// writing.
func (s *store) beginWordPressLive(ctx context.Context, id string, in WordPressLiveCheckInput, actor string) (live, from record, names []string, err error) {
	if _, names, err = s.backupReady(ctx, id); err != nil {
		return
	}
	if s.wordPressCopies == nil {
		err = ErrUnavailable
		return
	}
	anyway := func(record) bool { return true }
	if live, err = s.beginSiteRun(ctx, id, in.ExpectedRevision, actor, anyway); err != nil {
		return
	}
	if from, err = s.beginSiteRun(ctx, in.Source, in.SourceRevision, actor, anyway); err != nil {
		s.endInstall(id)
		return
	}
	for end := time.Now().Add(orWait(s.wordPressLiveFileWait, wordPressLiveFileWait)); ; {
		s.mu.Lock()
		running := s.fileRuns[id] + s.fileRuns[in.Source]
		s.mu.Unlock()
		if running == 0 {
			return
		}
		if err = pause(ctx, 50*time.Millisecond); err != nil || time.Now().After(end) {
			s.endInstall(id)
			s.endInstall(in.Source)
			return live, from, names, ErrConflict
		}
	}
}

// orWait is a test's own limit, or the constant.
func orWait(own, constant time.Duration) time.Duration {
	if own > 0 {
		return own
	}
	return constant
}

// pause waits, and no longer than the caller does.
func pause(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ErrUnavailable
	case <-timer.C:
		return nil
	}
}

// checkWordPressLive looks whether a copy can be put live now. It changes
// nothing.
func (s *store) checkWordPressLive(ctx context.Context, id string, in WordPressLiveCheckInput, actor string) (WordPressLiveCheck, error) {
	if ctx == nil || !validWordPressLiveCheck(in, id) {
		return WordPressLiveCheck{}, ErrInvalid
	}
	live, from, names, err := s.beginWordPressLive(ctx, id, in, actor)
	if err != nil {
		return WordPressLiveCheck{}, err
	}
	defer s.endInstall(id)
	defer s.endInstall(in.Source)
	work, cancel := context.WithTimeout(ctx, 2*wordPressCopyCheckTimeout)
	defer cancel()
	plan, err := s.planWordPressLive(work, live, from, in.FilesOnly, names)
	if err != nil {
		return WordPressLiveCheck{}, err
	}
	return WordPressLiveCheck{Version: plan.copied.version, NeedBytes: plan.need, UpdateDatabase: plan.updateDatabase}, nil
}

// wordPressLiveBackup refuses to start without the way back: the backup is one
// of the live website's own, new, and holds its database. It answers when that
// was begun.
func (s *store) wordPressLiveBackup(ctx context.Context, live record, backup, db string) (taken time.Time, err error) {
	t, err := s.configuredTarget()
	if err != nil {
		return taken, err
	}
	listing, cancel := context.WithTimeout(ctx, backupListTimeout)
	defer cancel()
	items, err := s.backup.Snapshots(listing, t, live)
	if err != nil {
		return taken, err
	}
	at := slices.IndexFunc(items, func(b Snapshot) bool {
		return b.ID == backup && time.Since(b.Time) < wordPressLiveBackupAge && slices.Contains(b.Databases, db)
	})
	if at < 0 {
		return taken, &WordPressCopyError{Reason: CopyBackup, Live: true}
	}
	return items[at].Time.UTC(), nil
}

// putWordPressLive fills a live website from its test copy. It ends when the
// caller goes away. It has the backup lock before it closes the website and
// keeps it for the way back (store_backup_lock.go), so a closed website waits for
// nobody's backup. What ends it before anything was replaced opens the website
// again at once; after that the website answers 503, and only undoWordPressLive,
// or a whole restore, opens it: nothing half done is ever shown.
func (s *store) putWordPressLive(ctx context.Context, id string, in WordPressLiveInput, actor string) (_ WordPressLiveResult, err error) {
	if ctx == nil || !validWordPressLive(in, id) {
		return WordPressLiveResult{}, ErrInvalid
	}
	if _, _, err = s.backupReady(ctx, id); err != nil {
		return WordPressLiveResult{}, err
	}
	waiting, stop := context.WithTimeout(ctx, orWait(s.wordPressLiveWait, wordPressLiveWait))
	unlock, err := s.lockBackupFor(waiting, id)
	stop()
	if err != nil {
		if ctx.Err() != nil {
			return WordPressLiveResult{}, ErrUnavailable
		}
		return WordPressLiveResult{}, &WordPressCopyError{Reason: CopyWait, Live: true}
	}
	defer func() { s.passBackupLock(id, unlock) }()
	live, from, names, err := s.beginWordPressLive(ctx, id, in.check(), actor)
	if err != nil {
		return WordPressLiveResult{}, err
	}
	defer s.endInstall(id)
	// The copy is busy only until it has been read.
	reading := true
	release := func() {
		if reading {
			reading = false
			s.endInstall(in.Source)
		}
	}
	defer release()
	work, cancel := context.WithTimeout(ctx, WordPressCopyTimeout)
	defer cancel()
	defer func() {
		if err != nil && errors.Is(work.Err(), context.DeadlineExceeded) && ctx.Err() == nil {
			err = &WordPressCopyError{Reason: CopyTooLong}
		}
	}()

	plan, err := s.planWordPressLive(work, live, from, in.FilesOnly, names)
	if err != nil {
		return WordPressLiveResult{}, err
	}
	taken, err := s.wordPressLiveBackup(work, live, in.Backup, plan.live.db)
	if err != nil {
		return WordPressLiveResult{}, err
	}
	result := WordPressLiveResult{Version: plan.copied.version, Replaced: []WordPressCopyAddress{}, UpdateDatabase: plan.updateDatabase}
	sources := wordPressCopyNames(plan.copied.domains, plan.copied.addresses, plan.host)
	own, both, err := s.readWordPressLiveOwn(work, from, live, sources, plan.host)
	if err != nil {
		return WordPressLiveResult{}, err
	}
	result.Rules = both
	was := wordPressLiveRecord{Source: in.Source, Backup: in.Backup, FilesOnly: in.FilesOnly, Database: plan.live.db, Uploads: plan.uploads, Taken: taken, Need: plan.whole,
		State: LiveFilling, Actor: actor, Reason: in.Reason, At: time.Now().UTC()}
	if err = s.wordPressCopies.KeepConfig(id, plan.live.config); err != nil {
		return WordPressLiveResult{}, err
	}
	if err = s.writeBackup(wordPressLiveKey(id), was); err != nil {
		return WordPressLiveResult{}, err
	}
	defer func() {
		if err == nil || was.Tables || was.Files {
			return
		}
		// Whatever it was, nothing of the website is another's yet.
		if e := s.reopenWordPressLive(ctx, live, was, plan.live.config); e != nil {
			logFailure("wordpress-live", id, "open the website again", e)
		}
	}()

	if err = s.closeWordPressLive(work, live, from, plan.live.config); err != nil {
		return WordPressLiveResult{}, err
	}
	kept, err := s.keepWordPressLiveOwn(work, live, &was)
	if err != nil {
		return WordPressLiveResult{}, err
	}
	if was.Changed, err = s.wordPressCopies.Newer(work, live, taken, slices.Concat(plan.keep, kept)); err != nil {
		return WordPressLiveResult{}, err
	}
	if !in.FilesOnly {
		// From here on nothing is ordered, and all that was is in this dump.
		err = s.withLeftover(work, []string{plan.live.db}, func(l backupLeftover) error {
			return s.wordPressCopies.KeepDatabase(work, live, plan.live.db, l)
		})
		if err != nil {
			return WordPressLiveResult{}, err
		}
		err = s.withLeftover(work, []string{plan.copied.db, plan.live.db}, func(l backupLeftover) error {
			return s.wordPressCopies.Database(work, from, live, plan.copied.db, plan.live.db, func() error {
				was.Tables = true
				return s.writeBackup(wordPressLiveKey(id), was)
			}, l)
		})
		if err != nil {
			return WordPressLiveResult{}, err
		}
	}
	was.Files = true
	if err = s.writeBackup(wordPressLiveKey(id), was); err != nil {
		return WordPressLiveResult{}, err
	}
	if err = s.wordPressCopies.Clear(work, live, plan.keep); err != nil {
		return WordPressLiveResult{}, aboutLive(err)
	}
	if result.Unread, err = s.wordPressCopies.Files(work, from, live, wordPressLiveLeft(plan.leave)...); err != nil {
		return WordPressLiveResult{}, err
	}
	release()
	for _, name := range wordPressLiveOwn {
		if err = s.putSiteFile(work, live, "public_html/"+name, own[name]); err != nil {
			return WordPressLiveResult{}, wordPressCopyFileFailed(err)
		}
	}

	var set *wordPressLiveKept
	if !in.FilesOnly {
		for _, pass := range wordPressCopyPasses(sources, plan.host, plan.https, from.Account.Home, live.Account.Home) {
			var n uint64
			err = s.wordPressCopyRun(work, "addresses", func(run context.Context) (err error) {
				n, err = s.wordPressCopies.Replace(run, live, pass)
				return err
			})
			if err != nil {
				return WordPressLiveResult{}, err
			}
			if pass.name == "" {
				continue
			}
			if last := len(result.Replaced) - 1; last < 0 || result.Replaced[last].Name != pass.name {
				result.Replaced = append(result.Replaced, WordPressCopyAddress{Name: pass.name})
			}
			result.Replaced[len(result.Replaced)-1].Count += n
		}
		set = &plan.was.Kept
	}
	var now wordPressCopyFound
	err = s.wordPressCopyRun(work, "finish", func(run context.Context) (err error) {
		now, err = s.wordPressCopies.State(run, live, set)
		return err
	})
	if err != nil {
		var failed *WordPressCopyError
		if errors.As(err, &failed) && failed.Reason != CopySlowRun {
			return WordPressLiveResult{}, &WordPressCopyError{Reason: CopyCheck, Detail: failed.Detail}
		}
		return WordPressLiveResult{}, err
	}
	if !now.sameLive(plan.was) {
		return WordPressLiveResult{}, &WordPressCopyError{Reason: CopyCheck, Detail: installDetail([]byte("WordPress answers as " + strings.Join(now.Addresses, " and ")))}
	}
	if err = s.openWordPressCopy(work, live); err != nil {
		return WordPressLiveResult{}, err
	}
	was.Opened = time.Now().UTC()
	if err = s.writeBackup(wordPressLiveKey(id), was); err != nil {
		return WordPressLiveResult{}, err
	}
	if err = s.putSiteFile(work, live, wordPressConfigFile, plan.live.config); err != nil {
		return WordPressLiveResult{}, wordPressCopyFileFailed(err)
	}
	s.restartPHP(work, live)
	s.emptySiteCache(work, "restore", live)
	was.State, was.Result = LiveDone, &result
	if err = s.writeBackup(wordPressLiveKey(id), was); err != nil {
		return WordPressLiveResult{}, err
	}
	s.setLiveFilling(id, false)
	return result, nil
}

// keepWordPressLiveOwn adds the live website's wordPressLiveOwn files to the way
// back, as they are now that it is closed, and answers the names of those it
// could: one that is no text comes from the backup.
func (s *store) keepWordPressLiveOwn(ctx context.Context, live record, was *wordPressLiveRecord) ([]string, error) {
	files, names := map[string][]byte{}, []string{}
	for _, name := range wordPressLiveOwn {
		data, _, err := s.readSiteFile(ctx, live, "public_html/"+name)
		if fileMissing(err) {
			continue
		}
		was.Own = append(was.Own, name)
		if err == nil && len(data) <= maxOLSFile {
			files[name] = data
			names = append(names, name)
		}
	}
	return names, s.wordPressCopies.KeepOwn(live.Account.ID, files)
}

// readWordPressLiveOwn reads the copy's wordPressLiveOwn files and writes them
// for the live website; one the copy has not is nil. Nothing is changed yet, so
// a file that text cannot be changed in refuses the whole.
func (s *store) readWordPressLiveOwn(ctx context.Context, from, live record, domains []string, host string) (own map[string][]byte, both bool, err error) {
	own = map[string][]byte{}
	for _, name := range wordPressLiveOwn {
		data, _, err := s.readSiteFile(ctx, from, "public_html/"+name)
		if fileMissing(err) {
			continue
		}
		if err != nil {
			return nil, false, wordPressCopyFileFailed(err)
		}
		data = sitesource.CopySitePaths(data, from.Account.Home, live.Account.Home)
		if name == ".htaccess" {
			data, both = sitesource.CopyHtaccess(data, domains, host)
		}
		own[name] = append([]byte{}, data...)
	}
	return own, both, nil
}

// closeWordPressLive answers every visitor 503 from here on, and waits for the
// pages that were being made. The folders the copy closes by its .htaccess files
// are closed before those files come, beside the live website's own.
func (s *store) closeWordPressLive(ctx context.Context, live, from record, config []byte) error {
	rules, err := s.checkAccess(ctx, from)
	if err != nil {
		return err
	}
	s.mu.Lock()
	in := s.access[live.Account.ID]
	s.mu.Unlock()
	// The .htaccess watcher would find half a website from here on.
	s.setLiveFilling(live.Account.ID, true)
	// These are newer than any check of the live website's files, whose rules
	// are all in them. An entry without a list is not read again after a restart.
	merged := siteAccess{Public: live.Ownership.Public, Rules: append([]htaccess.FolderRule{}, in.Rules...), Notes: in.Notes, checked: time.Now()}
	if merged.Notes == nil {
		merged.Notes = rules.Notes[:0:0]
	}
	for _, rule := range rules.Rules {
		if !slices.ContainsFunc(in.Rules, func(mine htaccess.FolderRule) bool { return mine.Path == rule.Path }) {
			merged.Rules = append(merged.Rules, rule)
		}
	}
	s.mu.Lock()
	err = s.installAccess(ctx, map[string]siteAccess{live.Account.ID: merged}, false)
	kept := sameAccess(s.access[live.Account.ID], merged)
	s.mu.Unlock()
	if err != nil {
		if errors.Is(err, ErrRecovery) || errors.Is(err, ErrUnavailable) {
			return err
		}
		return &WordPressCopyError{Reason: CopyClose, Live: true}
	}
	if !kept {
		return &WordPressCopyError{Reason: CopyClose, Live: true}
	}
	closed, err := sitesource.CloseWPConfig(config)
	if err != nil {
		return &WordPressCopyError{Reason: CopySettings, Live: true}
	}
	if err = s.putSiteFile(ctx, live, wordPressConfigFile, closed); err != nil {
		return aboutLive(wordPressCopyFileFailed(err))
	}
	// Else LiteSpeed goes on answering with the pages it keeps.
	s.emptySiteCache(ctx, "restore", live)
	if err = s.settleWordPress(ctx); err != nil {
		return err
	}
	// How long PHP goes on with a wp-config.php it has read is a setting of the
	// server (opcache.revalidate_freq and validate_timestamps), and can be for
	// ever. A new PHP has read none. It also ends a page that is still being
	// made, a cron job and an open terminal, which would write on.
	if err = s.native.RestartPHP(ctx, live); err != nil {
		return &WordPressCopyError{Reason: CopyClose, Live: true}
	}
	return nil
}

// restartPHP is for a website that has just been opened, or closed on its way
// back: PHP may still know its old wp-config.php, which said the other thing.
func (s *store) restartPHP(ctx context.Context, r record) {
	if err := s.native.RestartPHP(ctx, r); err != nil {
		logFailure("wordpress-live", r.Account.ID, "start the website's PHP again", err)
	}
}

// liveDoor is what a website's wp-config.php makes of its visitors.
type liveDoor int

const (
	doorOpen   liveDoor = iota // it is one of the website's own
	doorClosed                 // it is the one that answers 503
	doorGone                   // it is not there
	doorOdd                    // it is there, and no plain text file: not ours
)

func (s *store) websiteDoor(ctx context.Context, r record) (liveDoor, error) {
	config, _, err := s.readSiteFile(ctx, r, wordPressConfigFile)
	var refused *FileError
	switch {
	case err == nil && sitesource.WPConfigIsFilling(config):
		return doorClosed, nil
	case err == nil:
		return doorOpen, nil
	case fileMissing(err):
		return doorGone, nil
	case errors.As(err, &refused) && slices.Contains([]string{sitefiles.ErrBinary, sitefiles.ErrIsLink, sitefiles.ErrTooLarge, sitefiles.ErrNotAFile, sitefiles.ErrIsAFolder, sitefiles.ErrPermission}, refused.Code):
		return doorOdd, nil
	}
	return doorOpen, wordPressCopyFileFailed(err)
}

// websiteClosed: visitors get 503, because the file that says so is there. A
// website without one is somebody's work, whoever took it away.
func (s *store) websiteClosed(ctx context.Context, r record) (bool, error) {
	door, err := s.websiteDoor(ctx, r)
	return door == doorClosed, err
}

// closedFilling reads the record of a website that is not what it was, and
// whether visitors get 503. Without one that State is not LiveFilling.
func (s *store) closedFilling(ctx context.Context, r record) (was wordPressLiveRecord, closed bool, err error) {
	if _, err = s.readBackup(wordPressLiveKey(r.Account.ID), &was); err != nil || was.State != LiveFilling || s.wordPressCopies == nil {
		return was, false, err
	}
	closed, err = s.websiteClosed(ctx, r)
	return was, closed, err
}

// refuseClosed keeps a website that answers 503 out of the backups: it may be
// half its own and half its test copy's, and a backup of it, put back, would
// close it again.
func (s *store) refuseClosed(ctx context.Context, r record) error {
	_, closed, err := s.closedFilling(ctx, r)
	if err != nil {
		return ErrUnavailable
	}
	if closed {
		return &BackupError{Step: "closed", Detail: "The website answers every visitor with 503: putting its test copy live stopped before it was finished, so it can hold parts of both. Put the website back first."}
	}
	return nil
}

// clearClosed is what an ordinary restore of a website that answers 503 does
// before it writes the first file: what came from the test copy goes, so that
// the disk limit holds the backup's files. nil for any other website.
func (s *store) clearClosed(ctx context.Context, r record) (func() error, error) {
	was, closed, err := s.closedFilling(ctx, r)
	if err != nil {
		return nil, ErrUnavailable
	}
	if !closed || !was.Files {
		return nil, nil
	}
	return func() error {
		work, cancel := backupContext(ctx, backupTimeout)
		defer cancel()
		// The backup has been unpacked meanwhile, which can take hours.
		if closed, err := s.websiteClosed(work, r); err != nil {
			return ErrUnavailable
		} else if !closed {
			return nil
		}
		if err := s.clearCopied(work, r, was); err != nil {
			var failed *WordPressCopyError
			detail := ""
			if errors.As(err, &failed) {
				detail = failed.Detail
			}
			return &BackupError{Step: "copy", Detail: "The test copy's files could not be deleted. " + detail}
		}
		return nil
	}, nil
}

// clearCopied deletes what a live website has of its copy's files.
func (s *store) clearCopied(ctx context.Context, live record, was wordPressLiveRecord) error {
	for _, name := range wordPressLiveOwn {
		if slices.Contains(was.Own, name) {
			continue
		}
		if err := s.putSiteFile(ctx, live, "public_html/"+name, nil); err != nil {
			return wordPressCopyFileFailed(err)
		}
	}
	return s.wordPressCopies.Clear(ctx, live, was.keep())
}

// settleWordPress gives a page that was asked for just before a website was
// closed the time to end.
func (s *store) settleWordPress(ctx context.Context) error {
	return pause(ctx, orWait(s.wordPressLiveSettle, wordPressLiveSettle))
}

// reopenWordPressLive opens a website again in which nothing was replaced. It
// goes on when the caller goes away. config is its own wp-config.php, nil when
// it is in place.
func (s *store) reopenWordPressLive(ctx context.Context, live record, was wordPressLiveRecord, config []byte) error {
	work, cancel := backupContext(ctx, 2*time.Minute)
	defer cancel()
	if config != nil {
		if err := s.putSiteFile(work, live, wordPressConfigFile, config); err != nil {
			return wordPressCopyFileFailed(err)
		}
		s.restartPHP(work, live)
	}
	if live.Web.enabled() {
		// Rules of the copy that stay would close more than the website does.
		// The .htaccess watcher's next check takes them away too.
		if err := s.openWordPressCopy(work, live); err != nil {
			logFailure("wordpress-live", live.Account.ID, "the website's own .htaccess rules", err)
		}
	}
	s.emptySiteCache(work, "restore", live)
	return s.endWordPressLive(live.Account.ID, was)
}

// endWordPressLive: the website is what it was.
func (s *store) endWordPressLive(id string, was wordPressLiveRecord) error {
	if was.Undone == nil {
		was.Undone = was.lost()
	}
	was.restored()
	was.State, was.Tables, was.Files = LiveUndone, false, false
	if err := s.writeBackup(wordPressLiveKey(id), was); err != nil {
		return err
	}
	s.setLiveFilling(id, false)
	s.dropWayBack(id)
	return nil
}

func (s *store) dropWayBack(id string) {
	if err := s.wordPressCopies.DropWayBack(id); err != nil {
		logFailure("wordpress-live", id, "take the kept database away", err)
	}
}

func (s *store) setLiveFilling(id string, filling bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !filling {
		delete(s.liveFilling, id)
		return
	}
	if s.liveFilling == nil {
		s.liveFilling = map[string]bool{}
	}
	s.liveFilling[id] = true
}

// wordPressLiveRecords are all of them, by account.
func (s *store) wordPressLiveRecords() (map[string]wordPressLiveRecord, error) {
	out := map[string]wordPressLiveRecord{}
	err := s.db.View(func(tx *bolt.Tx) error {
		b := tx.Bucket(backupBucket)
		if b == nil {
			return nil
		}
		prefix := []byte(wordPressLivePrefix)
		c := b.Cursor()
		for k, raw := c.Seek(prefix); bytes.HasPrefix(k, prefix); k, raw = c.Next() {
			var was wordPressLiveRecord
			if err := json.Unmarshal(raw, &was); err != nil {
				return err
			}
			out[string(k[len(prefix):])] = was
		}
		return nil
	})
	if err != nil {
		return nil, ErrUnavailable
	}
	return out, nil
}

// loadLiveFilling runs once, before anything else has the store.
func (s *store) loadLiveFilling() error {
	all, err := s.wordPressLiveRecords()
	if err != nil {
		return err
	}
	for id, was := range all {
		if was.State == LiveFilling {
			s.setLiveFilling(id, true)
		}
	}
	return nil
}

// sweepWordPressLive, with backupMu held, takes away the kept databases that
// nothing goes back to: those of a website that is deleted, or settled, and of
// one whose copy is live and that nobody came back for.
func (s *store) sweepWordPressLive() {
	if s.wordPressCopies == nil {
		return
	}
	ids := s.wordPressCopies.WaysBack()
	if len(ids) == 0 {
		return
	}
	s.mu.Lock()
	items, err := s.records()
	s.mu.Unlock()
	if err != nil {
		return
	}
	for _, id := range ids {
		var was wordPressLiveRecord
		if _, err := s.readBackup(wordPressLiveKey(id), &was); err != nil {
			continue
		}
		if was.left() {
			s.leaveWordPressLive(id)
			continue
		}
		if _, there := accountRecord(items, id); !there || was.State != LiveFilling && was.State != LiveDone {
			s.dropWayBack(id)
		}
	}
}

// wordPressLiveNeeds are the backups that a website still goes back to, so the
// clean-up of old ones leaves them.
func (s *store) wordPressLiveNeeds() ([]string, error) {
	all, err := s.wordPressLiveRecords()
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	items, err := s.records()
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	var keep []string
	for id, was := range all {
		if _, there := accountRecord(items, id); there && was.Files && (was.State == LiveFilling || was.State == LiveDone) {
			keep = append(keep, was.Backup)
		}
	}
	return keep, nil
}

// passBackupLock ends what had backupMu for a website: while the website can
// still be asked to go back, the lock waits for that.
func (s *store) passBackupLock(id string, unlock func()) {
	var was wordPressLiveRecord
	if _, err := s.readBackup(wordPressLiveKey(id), &was); err != nil || !was.unsettled() {
		unlock()
		return
	}
	s.keepBackupLock(id, func() { s.leaveWordPressLive(id) })
}

// keepBackupLockAtStart is passBackupLock for the one website that was stopped
// halfway with the broker, if there is one. A website that was deleted since
// left its record, and has no next step.
func (s *store) keepBackupLockAtStart() {
	all, err := s.wordPressLiveRecords()
	s.mu.Lock()
	items, e := s.records()
	s.mu.Unlock()
	if err == nil {
		err = e
	}
	last := ""
	for id, was := range all {
		if _, there := accountRecord(items, id); there && was.unsettled() && (last == "" || was.At.After(all[last].At)) {
			last = id
		}
	}
	if err != nil || last == "" {
		s.backupMu.Unlock()
		return
	}
	s.passBackupLock(last, s.backupMu.Unlock)
}

// leaveWordPressLive runs when nobody said how a copy that is live does. People
// have used the website since, so nothing takes it back by itself any more.
func (s *store) leaveWordPressLive(id string) {
	if _, err := s.keepWordPressLive(id, ""); err != nil && !errors.Is(err, ErrConflict) {
		logFailure("wordpress-live", id, "keep the website that is live", err)
	}
}

// keepWordPressLive makes a copy that is live stay, whatever backup it had, or
// backup. With backup a person, or the panel, says so, and then it is for a
// website too that stopped halfway and was seen open. It answers the record as it
// is then. One that stopped halfway and is closed at this moment is not kept,
// because it would stay closed with nothing to put it back.
func (s *store) keepWordPressLive(id, backup string) (wordPressLiveRecord, error) {
	open := s.opensToVisitors(id)
	s.mu.Lock()
	defer s.mu.Unlock()
	var was wordPressLiveRecord
	if _, err := s.readBackup(wordPressLiveKey(id), &was); err != nil {
		return was, err
	}
	asked := backup != "" && was.State == LiveFilling && !was.SeenOpen.IsZero()
	if backup != "" && was.Backup != backup || was.State != LiveDone && !was.left() && !asked || was.State == LiveFilling && !open {
		return was, nil
	}
	// It is being put back, or filled again.
	if s.installing[id] {
		return was, ErrConflict
	}
	was.State = LiveKept
	if err := s.writeBackup(wordPressLiveKey(id), was); err != nil {
		return was, err
	}
	s.dropWayBack(id)
	return was, nil
}

// opensToVisitors: the website of an account that exists does not answer 503 as
// one that stopped halfway does.
func (s *store) opensToVisitors(id string) bool {
	s.mu.Lock()
	items, err := s.records()
	s.mu.Unlock()
	r, there := accountRecord(items, id)
	if err != nil || !there {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	closed, err := s.websiteClosed(ctx, r)
	return err == nil && !closed
}

// wordPressLiveState says how far putWordPressLive came with a backup, and with
// Keep makes the website stay as it is.
func (s *store) wordPressLiveState(ctx context.Context, id string, in WordPressLiveStateInput, actor string) (WordPressLiveState, error) {
	if ctx == nil || !validWordPressLiveState(in) || !validText(actor, 120) {
		return WordPressLiveState{}, ErrInvalid
	}
	r, _, err := s.backupReady(ctx, id)
	if err != nil {
		return WordPressLiveState{}, err
	}
	if s.wordPressCopies == nil {
		return WordPressLiveState{}, ErrUnavailable
	}
	var was wordPressLiveRecord
	if in.Keep {
		if was, err = s.keepWordPressLive(id, in.Backup); err == nil && was.State == LiveKept {
			s.freeBackupLock(id)
		}
	} else {
		_, err = s.readBackup(wordPressLiveKey(id), &was)
	}
	if err != nil {
		return WordPressLiveState{}, err
	}
	if was.Backup != in.Backup {
		return WordPressLiveState{State: LiveNone}, nil
	}
	s.mu.Lock()
	busy := s.installing[id]
	s.mu.Unlock()
	out := WordPressLiveState{State: was.State, Replaced: was.Tables || was.Files, Files: was.Files, Database: was.Tables, Busy: busy, Result: was.Result}
	if was.State == LiveFilling {
		// What visitors get is what the file says, not what was meant.
		door, err := s.websiteDoor(ctx, r)
		if err != nil {
			return WordPressLiveState{}, err
		}
		out.Closed, out.SeenOpen = door == doorClosed, !was.SeenOpen.IsZero()
		if !out.Closed && !busy {
			if was.whole() && door != doorGone {
				// Put back, and that could not be written down, or opened by
				// hand before anything was replaced.
				if was.Undone == nil {
					was.Undone = was.lost()
				}
				if err = s.endWordPressLive(id, was); err != nil {
					logFailure("wordpress-live", id, "the record of the website that is back", err)
				} else {
					s.freeBackupLock(id)
				}
				was.State = LiveUndone
				out.State = LiveUndone
			} else {
				s.seenOpen(id)
				out.SeenOpen = true
			}
		}
	}
	if was.State == LiveUndone {
		out.Undone = was.Undone
	}
	return out, nil
}

// seenOpen: a website that stopped halfway answers visitors again, or has no
// wp-config.php any more. That is written down, so that nothing puts it back by
// itself from here on, whatever becomes of that file; and the .htaccess watcher
// looks after it like any other. Not while something has it.
func (s *store) seenOpen(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.installing[id] {
		return
	}
	var was wordPressLiveRecord
	if _, err := s.readBackup(wordPressLiveKey(id), &was); err != nil || was.State != LiveFilling {
		return
	}
	if was.SeenOpen.IsZero() {
		was.sawOpen()
		if err := s.writeBackup(wordPressLiveKey(id), was); err != nil {
			logFailure("wordpress-live", id, "the record of the website that is open", err)
			return
		}
	}
	delete(s.liveFilling, id)
}

// followLiveFilling looks at the websites the .htaccess watcher passes over, and
// gives back those that are open by now, whoever opened them.
func (s *store) followLiveFilling(ctx context.Context) {
	s.mu.Lock()
	items, err := s.records()
	var closed []record
	for id := range s.liveFilling {
		if r, there := accountRecord(items, id); there && !s.installing[id] {
			closed = append(closed, r)
		}
	}
	s.mu.Unlock()
	if err != nil || ctx.Err() != nil {
		return
	}
	for _, r := range closed {
		if shut, err := s.websiteClosed(ctx, r); err == nil && !shut {
			s.seenOpen(r.Account.ID)
		}
	}
}

// restoredWordPressLive: a restore somebody asked for put parts of a website
// back whose test copy was put live. With all of them, its own way back ends. A
// backup that was made of a closed website puts back nothing of it: the website
// is closed still, and goes back as before. failed: the restore stopped after the
// files, so what it was to do with a database is not known.
func (s *store) restoredWordPressLive(ctx context.Context, r record, files bool, dbs []string, failed bool) {
	id := r.Account.ID
	var was wordPressLiveRecord
	if found, err := s.readBackup(wordPressLiveKey(id), &was); err != nil || !found || was.State != LiveFilling && was.State != LiveDone {
		return
	}
	database := slices.Contains(dbs, was.Database)
	if !files && !database || failed && was.State != LiveFilling {
		return
	}
	work, cancel := backupContext(ctx, 2*time.Minute)
	defer cancel()
	note := func(err error) {
		if err != nil {
			logFailure("restore", id, "the record of the copy that was put live", err)
		}
	}
	if was.State == LiveDone {
		// It is what somebody made of it now, and no way back holds that.
		was.State = LiveKept
		err := s.writeBackup(wordPressLiveKey(id), was)
		if err == nil {
			s.dropWayBack(id)
		}
		note(err)
		return
	}
	closed, err := s.websiteClosed(work, r)
	if err != nil || files && closed {
		note(err)
		return
	}
	was.Result = nil // it has not the whole copy any more
	if files {
		was.Files, was.ByRestore = false, restoredFiles
		s.restartPHP(work, r)
	}
	if database {
		was.Tables, was.ByRestore = false, restoredDatabase
	}
	if failed && !was.FilesOnly && s.wordPressCopies.KeptDatabase(id, was.Database) {
		// The import may have stopped halfway, also over one that was back
		// before. What was kept when the website was closed is whole.
		was.Tables = true
	}
	switch {
	case closed:
		note(s.writeBackup(wordPressLiveKey(id), was))
	case !was.Tables && !was.Files && failed:
		// Nothing of its database is kept: it never was the copy's.
		was.Undone = nil
		note(s.endWordPressLive(id, was))
	case !was.Tables && !was.Files:
		was.ByRestore, was.Undone = restoredBoth, &WordPressLiveUndoResult{Restored: true}
		note(s.endWordPressLive(id, was))
	default:
		// People use it from here on, with the part that is not back.
		if was.Opened.IsZero() {
			was.Opened = time.Now().UTC()
		}
		was.sawOpen()
		was.Undone = nil
		note(s.writeBackup(wordPressLiveKey(id), was))
		s.setLiveFilling(id, false)
	}
}

// Why undoWordPressLive leaves a website as it is.
var (
	errLiveWasOpen  = &BackupError{Step: "open", Detail: "The website has been open since it was closed, so nothing puts it back by itself: what people did on it meanwhile would be lost."}
	errLiveNowOpen  = &BackupError{Step: "open", Detail: "The website was opened while it was being put back, so that stopped: what people do on it would be lost."}
	errLiveTooLate  = &BackupError{Step: "open", Detail: "Getting the backup ready took too long after the copy went live: people may use the website by now, and what they did on it would be lost."}
	errLiveNoBackup = &BackupError{Step: "gone", Detail: "The backup with the website's own files is not in the backup storage any more, so nothing was changed."}
	errLiveOddDoor  = &BackupError{Step: "config", Detail: "The website's public_html/wp-config.php is no plain text file, so the website could not be closed and nothing was changed."}
)

// wayBackGone: what was kept on the server when a website was closed is gone.
func wayBackGone(what string) error {
	return &BackupError{Step: "kept", Detail: "The website's own " + what + ", kept on the server when it was closed, is not there any more, so nothing was changed."}
}

// undoWordPressLive makes a website what it was before putWordPressLive: what
// was replaced is put back, the files from the backup and the database from the
// dump made once the website was closed, and nothing else is touched. It goes on
// when the caller goes away, as every restore does, and the website answers 503
// until all of it is there. After a failure it can be asked for again.
//
// What it may do to an open website depends on in.Seen (mayUndo), and is decided
// here, from the website as it is now. An undo of a copy that is live is one try:
// from then on the record is that of a website that stopped halfway and is open,
// so when it does not work only a person has it put back.
//
// An open website is closed only once its files are unpacked and its dump is
// there, and nothing is replaced on one that somebody opened meanwhile.
func (s *store) undoWordPressLive(ctx context.Context, id string, in WordPressLiveUndoInput, actor string) (_ WordPressLiveUndoResult, err error) {
	if ctx == nil || !validWordPressLiveUndo(in) || !validText(actor, 120) {
		return WordPressLiveUndoResult{}, ErrInvalid
	}
	if _, _, err := s.backupReady(ctx, id); err != nil {
		return WordPressLiveUndoResult{}, err
	}
	if s.wordPressCopies == nil {
		return WordPressLiveUndoResult{}, ErrUnavailable
	}
	var was wordPressLiveRecord
	settled := func() (bool, WordPressLiveUndoResult, error) {
		was = wordPressLiveRecord{}
		_, err := s.readBackup(wordPressLiveKey(id), &was)
		switch {
		case err != nil || was.Backup != in.Backup:
			return true, WordPressLiveUndoResult{}, err
		case was.State == LiveUndone && was.Undone != nil:
			return true, *was.Undone, nil
		case was.State != LiveFilling && was.State != LiveDone:
			return true, WordPressLiveUndoResult{}, ErrConflict
		}
		return false, WordPressLiveUndoResult{}, nil
	}
	if done, out, err := settled(); done {
		return out, err
	}
	restore := RestoreInput{ExpectedRevision: in.ExpectedRevision, Snapshot: in.Backup, Files: true, Databases: []string{}, Reason: in.Reason}
	live, _, names, err := s.beginRestore(ctx, id, restore)
	if err != nil {
		return WordPressLiveUndoResult{}, err
	}
	defer s.endInstall(id)
	// Kept, or put back, while this one began.
	if done, out, err := settled(); done {
		return out, err
	}
	config, err := s.wordPressCopies.KeptConfig(id)
	if err != nil {
		return WordPressLiveUndoResult{}, err
	}
	if config == nil {
		return WordPressLiveUndoResult{}, wayBackGone("wp-config.php")
	}
	if was.Tables && !s.wordPressCopies.KeptDatabase(id, was.Database) {
		return WordPressLiveUndoResult{}, wayBackGone("database " + was.Database)
	}
	done := was.State == LiveDone
	if done {
		was.State, was.SeenOpen = LiveFilling, was.Opened
		if err = s.writeBackup(wordPressLiveKey(id), was); err != nil {
			return WordPressLiveUndoResult{}, err
		}
	}
	// What visitors get is what the file says, not what the record does.
	door, err := s.websiteDoor(ctx, live)
	if err != nil {
		return WordPressLiveUndoResult{}, aboutLive(err)
	}
	closed, replaced := door == doorClosed, was.Tables || was.Files
	if (replaced || door == doorGone) && !was.mayUndo(in.Seen, closed, done) {
		if !closed {
			s.freeBackupLock(id) // nobody goes on with it soon
		}
		return WordPressLiveUndoResult{}, s.leaveOpen(id, was, errLiveWasOpen)
	}
	if replaced && door == doorOdd {
		return WordPressLiveUndoResult{}, errLiveOddDoor
	}
	before := was
	if replaced && !(closed && was.SeenOpen.IsZero()) {
		was.reopened()
	}
	// An earlier try that stopped after it had put all of it back goes on below.
	began := was.Undone != nil
	if !began {
		was.Undone = was.lost()
	}
	if !replaced && (!closed || !began) {
		if !closed && door != doorGone {
			config = nil
		}
		if err = s.reopenWordPressLive(ctx, live, was, config); err != nil {
			return WordPressLiveUndoResult{}, aboutLive(err)
		}
		// Kept for this, maybe by the start of a broker that was stopped.
		s.freeBackupLock(id)
		return *was.Undone, nil
	}

	work, cancel := backupContext(ctx, 2*backupTimeout)
	defer cancel()
	unlock, err := s.lockBackupFor(work, id)
	if err != nil {
		return WordPressLiveUndoResult{}, ErrUnavailable
	}
	defer func() { s.passBackupLock(id, unlock) }()
	save := func() error { return s.writeBackup(wordPressLiveKey(id), was) }
	// shut runs just before each part is replaced: the wait for the lock and the
	// unpacking can take hours. A website that is open when this begins is closed
	// the first time; one that somebody has opened since is left alone.
	clear := func() error { return s.clearCopied(work, live, was) }
	shut := func() error {
		if closed {
			if now, err := s.websiteClosed(work, live); err != nil || now {
				return err
			}
			return s.leaveOpen(id, was, errLiveNowOpen)
		}
		if in.Seen == UndoSawFail && !before.justLive() {
			return s.leaveOpen(id, before, errLiveTooLate)
		}
		was.SeenOpen, was.Result = time.Time{}, nil
		if err := save(); err != nil {
			return err
		}
		s.setLiveFilling(id, true)
		if err := s.closeCopied(work, live, before, clear); err != nil {
			return err
		}
		closed = true
		return nil
	}
	if closed {
		was.SeenOpen, was.Result = time.Time{}, nil
		if err = save(); err != nil {
			return WordPressLiveUndoResult{}, err
		}
		s.setLiveFilling(id, true)
	}
	if was.Files {
		restore.clear = func() error {
			if err := shut(); err != nil {
				return err
			}
			return clear()
		}
		restore.back = &websiteBack{need: was.Need, keep: was.keep()}
		own, err := s.wordPressCopies.KeptOwn(id)
		if err != nil {
			return WordPressLiveUndoResult{}, err
		}
		if _, _, err = s.restoreLocked(work, live, names, restore, nil); err != nil {
			if errors.Is(err, errNotItsBackup) {
				err = errLiveNoBackup
			}
			return WordPressLiveUndoResult{}, aboutLive(err)
		}
		// These can be newer than the backup, or gone since.
		for _, name := range wordPressLiveOwn {
			data, kept := own[name]
			if !kept && slices.Contains(was.Own, name) {
				continue
			}
			if err = s.putSiteFile(work, live, "public_html/"+name, data); err != nil {
				return WordPressLiveUndoResult{}, aboutLive(wordPressCopyFileFailed(err))
			}
		}
		// The next try, if there is one, does not unpack them again.
		was.Files = false
		if err = save(); err != nil {
			return WordPressLiveUndoResult{}, err
		}
	}
	if was.Tables {
		if err = shut(); err != nil {
			return WordPressLiveUndoResult{}, aboutLive(err)
		}
		err = s.withLeftover(work, []string{was.Database}, func(l backupLeftover) error {
			return s.wordPressCopies.LoadKept(work, live, was.Database, l)
		})
		if err != nil {
			return WordPressLiveUndoResult{}, aboutLive(err)
		}
		was.Tables = false
		if err = save(); err != nil {
			return WordPressLiveUndoResult{}, err
		}
	}
	if live.Web.enabled() {
		// An object cache on the server still holds the copy's options and posts.
		// Its keys are the website's own, and only its WordPress can empty it.
		closed, err := sitesource.CloseWPConfig(config)
		if err == nil {
			err = s.putSiteFile(work, live, wordPressConfigFile, closed)
		}
		if err == nil {
			err = s.wordPressCopyRun(work, "finish", func(run context.Context) error {
				_, err := s.wordPressCopies.State(run, live, nil)
				return err
			})
		}
		if err != nil {
			logFailure("wordpress-live", id, "empty the website's object cache", err)
		}
		if err := s.openWordPressCopy(work, live); err != nil {
			return WordPressLiveUndoResult{}, aboutLive(err)
		}
	}
	if err = s.putSiteFile(work, live, wordPressConfigFile, config); err != nil {
		return WordPressLiveUndoResult{}, aboutLive(wordPressCopyFileFailed(err))
	}
	s.restartPHP(work, live)
	s.emptySiteCache(work, "restore", live)
	if err = s.endWordPressLive(id, was); err != nil {
		return WordPressLiveUndoResult{}, err
	}
	return *was.Undone, nil
}

// leaveOpen writes down, for the undo that has the website, that it is open, and
// answers why it stops.
func (s *store) leaveOpen(id string, was wordPressLiveRecord, why error) error {
	was.sawOpen()
	if err := s.writeBackup(wordPressLiveKey(id), was); err != nil {
		return err
	}
	s.setLiveFilling(id, false)
	return why
}

// closeCopied closes a website that is open with its copy's content, before is
// its record, so that it can go back. A disk limit that is full refuses even the
// small file this takes: then clear makes room first, and for that moment
// visitors get an error of the web server instead of the 503. When it cannot be
// closed it is open as before, and the record says so.
func (s *store) closeCopied(ctx context.Context, live record, before wordPressLiveRecord, clear func() error) error {
	id := live.Account.ID
	err := s.putSiteFile(ctx, live, wordPressConfigFile, sitesource.WPConfigFilling)
	var refused *FileError
	if errors.As(err, &refused) && refused.Code == sitefiles.ErrQuota && before.Files {
		if err = clear(); err != nil {
			return err
		}
		err = s.putSiteFile(ctx, live, wordPressConfigFile, sitesource.WPConfigFilling)
	} else if err != nil {
		if closed, unknown := s.websiteClosed(ctx, live); unknown == nil && !closed {
			if e := s.writeBackup(wordPressLiveKey(id), before); e != nil {
				logFailure("wordpress-live", id, "the record of the website that is still open", e)
			}
			s.setLiveFilling(id, false)
		}
	}
	if err != nil {
		return wordPressCopyFileFailed(err)
	}
	s.emptySiteCache(ctx, "restore", live)
	if err = s.settleWordPress(ctx); err != nil {
		return err
	}
	s.restartPHP(ctx, live)
	return nil
}

// fileMissing: the file helper found no such file.
func fileMissing(err error) bool {
	var refused *FileError
	return errors.As(err, &refused) && refused.Code == sitefiles.ErrNotFound
}

// putSiteFile makes a text file of a website what data is, whether it is there
// or not, and with nil takes it away. The mode of one that is there stays.
func (s *store) putSiteFile(ctx context.Context, r record, path string, data []byte) error {
	if data == nil {
		_, err := s.askHelper(ctx, r, sitefiles.Request{Op: sitefiles.OpDelete, Path: path}, nil, nil)
		if fileMissing(err) {
			return nil
		}
		return err
	}
	there, version, err := s.readSiteFile(ctx, r, path)
	if err != nil && !fileMissing(err) {
		return err
	}
	if err == nil && bytes.Equal(there, data) {
		return nil
	}
	return s.writeSiteFile(ctx, r, path, data, version)
}
