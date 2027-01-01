package hostaccounts

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"sifruno/internal/htaccess"
	"sifruno/internal/sitefiles"
	"sifruno/internal/sitesource"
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
	if _, err = sitesource.CloseWPConfig(plan.live.config); err != nil {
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
	databases := plan.copied.database + plan.live.database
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
		if copied.DBCode < plan.was.DBVersion {
			return refuse(CopyOlder, "", false)
		}
		plan.updateDatabase = copied.DBCode != plan.was.DBVersion
		databases = 0
	} else if copied.Prefix != plan.was.Prefix {
		return refuse(CopyPrefix, "", false)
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
	if err = wordPressCopyFitsPlan(live, plan.copied.files); err != nil {
		return wordPressLivePlan{}, aboutLive(err)
	}
	// Going back must have room too: the backup is unpacked beside the
	// website before it is put back.
	files := plan.copied.files + plan.live.files
	plan.need = wordPressCopyNeed(files, databases)
	if err = s.wordPressCopies.Fits(live, files, databases); err != nil {
		return wordPressLivePlan{}, err
	}
	return plan, nil
}

// beginWordPressLive holds both websites, each at the revision the caller saw.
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
	}
	return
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
// of the live website's own, new, and holds its database.
func (s *store) wordPressLiveBackup(ctx context.Context, live record, backup, db string) error {
	t, err := s.configuredTarget()
	if err != nil {
		return err
	}
	listing, cancel := context.WithTimeout(ctx, backupListTimeout)
	defer cancel()
	items, err := s.backup.Snapshots(listing, t, live)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(items, func(b Snapshot) bool {
		return b.ID == backup && time.Since(b.Time) < wordPressLiveBackupAge && slices.Contains(b.Databases, db)
	}) {
		return &WordPressCopyError{Reason: CopyBackup, Live: true}
	}
	return nil
}

// putWordPressLive fills a live website from its test copy. It ends when the
// caller goes away. Whatever ends it after the website was closed, the website
// answers 503 from then on, and only undoWordPressLive, or a whole restore,
// opens it again: nothing half done is ever shown.
func (s *store) putWordPressLive(ctx context.Context, id string, in WordPressLiveInput, actor string) (_ WordPressLiveResult, err error) {
	if ctx == nil || !validWordPressLive(in, id) {
		return WordPressLiveResult{}, ErrInvalid
	}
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
	if err = s.wordPressLiveBackup(work, live, in.Backup, plan.live.db); err != nil {
		return WordPressLiveResult{}, err
	}
	result := WordPressLiveResult{Version: plan.copied.version, Replaced: []WordPressCopyAddress{}, UpdateDatabase: plan.updateDatabase}
	sources := wordPressCopyNames(plan.copied.domains, plan.copied.addresses, plan.host)
	own, both, err := s.readWordPressLiveOwn(work, from, live, sources, plan.host)
	if err != nil {
		return WordPressLiveResult{}, err
	}
	result.Rules = both
	record := wordPressLiveRecord{Source: in.Source, Backup: in.Backup, FilesOnly: in.FilesOnly, Database: plan.live.db, Uploads: plan.uploads, State: liveFilling, Actor: actor, Reason: in.Reason, At: time.Now().UTC()}
	for _, name := range wordPressLiveOwn {
		_, _, err := s.readSiteFile(work, live, "public_html/"+name)
		if !fileMissing(err) {
			record.Own = append(record.Own, name)
		}
	}
	if err = s.writeBackup(wordPressLiveKey(id), record); err != nil {
		return WordPressLiveResult{}, err
	}

	if err = s.closeWordPressLive(work, live, from, plan.live.config); err != nil {
		return WordPressLiveResult{}, err
	}
	if !in.FilesOnly {
		if err = s.copyWordPressDatabase(work, from, live, plan.copied.db, plan.live.db, true); err != nil {
			return WordPressLiveResult{}, err
		}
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
	if err = s.putSiteFile(work, live, wordPressConfigFile, plan.live.config); err != nil {
		return WordPressLiveResult{}, wordPressCopyFileFailed(err)
	}
	s.emptySiteCache(work, "restore", live)
	record.State = liveDone
	if err = s.writeBackup(wordPressLiveKey(id), record); err != nil {
		return WordPressLiveResult{}, err
	}
	return result, nil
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

// closeWordPressLive answers every visitor 503 from here on. The folders the
// copy closes by its .htaccess files are closed before those files come, beside
// the live website's own.
func (s *store) closeWordPressLive(ctx context.Context, live, from record, config []byte) error {
	rules, err := s.checkAccess(ctx, from)
	if err != nil {
		return err
	}
	s.mu.Lock()
	in := s.access[live.Account.ID]
	s.mu.Unlock()
	merged := siteAccess{Public: live.Ownership.Public, Rules: slices.Clone(in.Rules), Notes: in.Notes}
	for _, rule := range rules.Rules {
		if !slices.ContainsFunc(in.Rules, func(mine htaccess.FolderRule) bool { return mine.Path == rule.Path }) {
			merged.Rules = append(merged.Rules, rule)
		}
	}
	s.mu.Lock()
	err = s.installAccess(ctx, map[string]siteAccess{live.Account.ID: merged}, false)
	kept := len(s.access[live.Account.ID].Rules) == len(merged.Rules)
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
	return nil
}

// undoWordPressLive puts public_html, and with the database the tables, back as
// the backup has them. It goes on when the caller goes away, as every restore
// does, and the website answers 503 until all of it is there. After a failure it
// can be asked for again.
func (s *store) undoWordPressLive(ctx context.Context, id string, in WordPressLiveUndoInput, actor string) (WordPressLiveUndoResult, error) {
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
	found, err := s.readBackup(wordPressLiveKey(id), &was)
	if err != nil {
		return WordPressLiveUndoResult{}, err
	}
	if !found || was.Backup != in.Backup {
		return WordPressLiveUndoResult{}, nil
	}
	if was.State == liveUndone {
		return WordPressLiveUndoResult{Restored: true}, nil
	}
	work, cancel := backupContext(ctx, 2*backupTimeout)
	defer cancel()
	var live record
	back := &websiteBack{}
	restore := RestoreInput{ExpectedRevision: in.ExpectedRevision, Snapshot: in.Backup, Files: true, Databases: []string{}, Reason: in.Reason, back: back}
	if was.FilesOnly {
		back.keep = []string{was.Uploads}
	} else {
		restore.Databases = []string{was.Database}
	}
	back.clear = func() error {
		s.mu.Lock()
		r, err := s.recordByID(id)
		s.mu.Unlock()
		if err != nil {
			return err
		}
		live = r
		if err = s.putSiteFile(work, live, wordPressConfigFile, sitesource.WPConfigFilling); err != nil {
			return wordPressCopyFileFailed(err)
		}
		s.emptySiteCache(work, "restore", live)
		for _, name := range wordPressLiveOwn {
			if slices.Contains(was.Own, name) {
				continue
			}
			if err = s.putSiteFile(work, live, "public_html/"+name, nil); err != nil {
				return wordPressCopyFileFailed(err)
			}
		}
		return s.wordPressCopies.Clear(work, live, back.keep)
	}
	if _, _, err = s.restoreInto(ctx, id, restore, nil); err != nil {
		return WordPressLiveUndoResult{}, aboutLive(err)
	}
	if live.Web.enabled() {
		if err = s.openWordPressCopy(work, live); err != nil {
			return WordPressLiveUndoResult{}, aboutLive(err)
		}
	}
	was.State = liveUndone
	if err = s.writeBackup(wordPressLiveKey(id), was); err != nil {
		return WordPressLiveUndoResult{}, err
	}
	return WordPressLiveUndoResult{Restored: true}, nil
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
	_, version, err := s.readSiteFile(ctx, r, path)
	if err != nil && !fileMissing(err) {
		return err
	}
	return s.writeSiteFile(ctx, r, path, data, version)
}
