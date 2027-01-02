package hostaccounts

import (
	"bytes"
	"context"
	"errors"
	"io"
	"slices"
	"strings"
	"time"

	"sifruno/internal/olsweb"
	"sifruno/internal/sitefiles"
	"sifruno/internal/sitesource"
)

// wordPressCopier does the steps of a WordPress copy that run programs. Each
// takes the record of the website whose user it runs as. The Linux one is the
// real one (wordpress_copy_linux.go); tests use a fake.
type wordPressCopier interface {
	// Ask runs the source's WordPress and reads what it says of itself.
	Ask(ctx context.Context, r record) (wordPressCopyFound, error)
	// Measure is what its files and its database db take, or why db cannot be
	// copied.
	Measure(ctx context.Context, r record, db string) (files, database uint64, err error)
	// Fits refuses what the server's disks have no room for.
	Fits(need wordPressCopyRoom) error
	// Empty refuses a copy whose public_html or database holds anything.
	Empty(ctx context.Context, r record, db string) error
	// Database puts from's database into to's, which has nothing. With replace
	// it loses what it has: that runs first, just before, and can stop it.
	Database(ctx context.Context, from, to record, fromDB, toDB string, replace func() error, l backupLeftover) error
	// Files puts from's public_html into to's, without the names in left at its
	// top. unread: some could not be read.
	Files(ctx context.Context, from, to record, left ...string) (unread bool, err error)
	// Replace runs one pass through the copy's database.
	Replace(ctx context.Context, r record, p wordPressCopyPass) (uint64, error)
	// Finish makes the copy's WordPress a copy and reads what it says then.
	Finish(ctx context.Context, r record, https bool) (wordPressCopyFound, error)
	// State reads what a live website keeps when its copy is put live. With set
	// it gives those options back first.
	State(ctx context.Context, r record, set *wordPressLiveKept) (wordPressCopyFound, error)
	// Locked is a folder of public_html its own user may not write in, which
	// Clear could not empty; empty when there is none.
	Locked(ctx context.Context, r record) (string, error)
	// Linked is a link that takes what is put into a folder of public_html to
	// another place: on the way to it, or in it; empty when there is none.
	Linked(ctx context.Context, r record, folder string) (string, error)
	// Whole is what public_html takes, all of it.
	Whole(ctx context.Context, r record) (uint64, error)
	// Held is what its files take without the names in left at the top, and
	// Freed what Clear with keep would give back to the website's disk limit.
	Held(ctx context.Context, r record, left []string) (uint64, error)
	Freed(ctx context.Context, r record, keep []string) (uint64, error)
	// Newer: a file that Clear would delete was added or changed since.
	Newer(ctx context.Context, r record, since time.Time, keep []string) (bool, error)
	// Clear deletes what public_html holds but wordPressLiveStays and the
	// folders in keep.
	Clear(ctx context.Context, r record, keep []string) error
	// KeepConfig begins the way back of a website that is about to be closed,
	// with its wp-config.php, and takes an earlier one's place. KeptConfig reads
	// it, nil when there is none.
	KeepConfig(id string, config []byte) error
	KeptConfig(id string) ([]byte, error)
	// KeepOwn adds those of wordPressLiveOwn the website had once it was
	// closed, by name, and KeptOwn reads them.
	KeepOwn(id string, files map[string][]byte) error
	KeptOwn(id string) (map[string][]byte, error)
	// KeepDatabase adds the database as it is now, and LoadKept puts that back
	// in place of what the database has then. KeptDatabase: it is there.
	KeepDatabase(ctx context.Context, r record, db string, l backupLeftover) error
	KeptDatabase(id, db string) bool
	LoadKept(ctx context.Context, r record, db string, l backupLeftover) error
	// DropWayBack removes it; WaysBack are the accounts that have one.
	DropWayBack(id string) error
	WaysBack() []string
}

// wordPressCopySource is what the check found.
type wordPressCopySource struct {
	config             []byte
	db, version        string
	domains, addresses []string
	files, database    uint64
}

// checkWordPressCopy looks whether a live website's WordPress can be copied.
// It reads, as the website's own user, and changes nothing.
func (s *store) checkWordPressCopy(ctx context.Context, id string, in WordPressCopyCheckInput, actor string) (WordPressCopyCheck, error) {
	if ctx == nil || in.ExpectedRevision == 0 {
		return WordPressCopyCheck{}, ErrInvalid
	}
	_, names, err := s.backupReady(ctx, id)
	if err != nil {
		return WordPressCopyCheck{}, err
	}
	if s.wordPressCopies == nil {
		return WordPressCopyCheck{}, ErrUnavailable
	}
	r, err := s.beginSiteRun(ctx, id, in.ExpectedRevision, actor, func(record) bool { return true })
	if err != nil {
		return WordPressCopyCheck{}, err
	}
	defer s.endInstall(id)
	work, cancel := context.WithTimeout(ctx, wordPressCopyCheckTimeout)
	defer cancel()
	found, err := s.wordPressCopySource(work, r, names)
	if err != nil {
		return WordPressCopyCheck{}, err
	}
	// The copy gets the same disk limit, which can have been made smaller than
	// what the website takes.
	if err = wordPressCopyFitsPlan(r, found.files); err == nil {
		err = s.wordPressCopies.Fits(wordPressCopyNeed(found.files, found.database))
	}
	if err != nil {
		return WordPressCopyCheck{}, err
	}
	return WordPressCopyCheck{Version: found.version, FilesBytes: found.files, DatabaseBytes: found.database, NeedBytes: wordPressCopyNeed(found.files, found.database).total()}, nil
}

func wordPressCopyFitsPlan(r record, files uint64) error {
	if limit := uint64(r.Web.QuotaMiB) << 20; files > limit {
		return &WordPressCopyError{Reason: CopyPlanSpace, Need: files, Free: limit}
	}
	return nil
}

// wordPressCopySource reads the source and refuses what cannot be copied
// whole. names are the usernames of every account: a wp-config.php can name
// any database, and only one of this account's own is read.
func (s *store) wordPressCopySource(ctx context.Context, r record, names []string) (wordPressCopySource, error) {
	refuse := func(reason, detail string) (wordPressCopySource, error) {
		return wordPressCopySource{}, &WordPressCopyError{Reason: reason, Detail: detail}
	}
	if s.inContainer(r.Account.ID) {
		return refuse(CopyContainer, "")
	}
	if len(olsweb.FolderRealmFiles(recordProtection(r).Folders)) > 0 {
		return refuse(CopyPasswords, "")
	}
	domains, ok := siteNames(r)
	if !ok {
		return wordPressCopySource{}, ErrUnavailable
	}
	config, _, err := s.readSiteFile(ctx, r, wordPressConfigFile)
	var refused *FileError
	switch {
	case errors.As(err, &refused):
		return refuse(CopyConfig, refused.Code)
	case err != nil:
		return wordPressCopySource{}, err
	case sitesource.WPConfigMultisite(config):
		return refuse(CopyMultisite, "")
	}
	parsed, err := sitesource.ParseWPConfig(config)
	if err != nil {
		return refuse(CopyConfig, "unread")
	}
	// The whole rewrite is tried before anything is made.
	trial := sitesource.WPConfigCopy{Name: "a", User: "a", Password: "a", Host: wpDBHost, Domains: domains, URL: "http://a", Home: r.Account.Home, CopyHome: "/a"}
	if _, err = sitesource.CopyWPConfig(config, trial); err != nil {
		return refuse(CopyConfig, "unread")
	}
	asking, cancel := context.WithTimeout(ctx, wordPressCopyAskTimeout)
	defer cancel()
	found, err := s.wordPressCopies.Ask(asking, r)
	switch {
	case err != nil && asking.Err() != nil && ctx.Err() == nil:
		return refuse(CopySlow, "")
	case err != nil:
		return wordPressCopySource{}, err
	case found.Multisite:
		return refuse(CopyMultisite, "")
	case !found.Inside:
		return refuse(CopyPlace, "")
	case found.DBName != parsed.Name:
		return refuse(CopyConfig, "unread")
	}
	if _, own := accountDatabases([]string{found.DBName}, r.Account.Username, names); !own || !(sitesource.WPConfig{Host: found.DBHost}).LocalDatabase() {
		return refuse(CopyDatabase, "")
	}
	files, database, err := s.wordPressCopies.Measure(ctx, r, found.DBName)
	if err != nil {
		return wordPressCopySource{}, err
	}
	return wordPressCopySource{config: config, db: found.DBName, version: found.Version, domains: domains, addresses: found.Addresses, files: files, database: database}, nil
}

// copyWordPress fills an account's empty website from another's WordPress. It
// ends when the caller goes away: what it made is then half a copy, which the
// panel takes away with the account, and which answers 503 until then. What
// root made for it (the dump, two MariaDB users) is on the backup leftover
// list. A copy that runs past WordPressCopyTimeout, and not its caller, is
// CopyTooLong, whatever step it was on.
func (s *store) copyWordPress(ctx context.Context, id string, in WordPressCopyInput, actor string) (_ WordPressCopyResult, err error) {
	if ctx == nil || !validWordPressCopy(in, id) {
		return WordPressCopyResult{}, ErrInvalid
	}
	_, names, err := s.backupReady(ctx, in.Source)
	if err != nil {
		return WordPressCopyResult{}, err
	}
	if s.wordPressCopies == nil {
		return WordPressCopyResult{}, ErrUnavailable
	}
	from, err := s.beginSiteRun(ctx, in.Source, in.SourceRevision, actor, func(record) bool { return true })
	if err != nil {
		return WordPressCopyResult{}, err
	}
	// The source is busy only until it has been read.
	reading := true
	release := func() {
		if reading {
			reading = false
			s.endInstall(in.Source)
		}
	}
	defer release()
	to, err := s.beginSiteRun(ctx, id, in.ExpectedRevision, actor, func(r record) bool { return ownsCopyDatabase(in, r.Account.Username, names) })
	if err != nil {
		return WordPressCopyResult{}, err
	}
	defer s.endInstall(id)
	work, cancel := context.WithTimeout(ctx, WordPressCopyTimeout)
	defer cancel()
	defer func() {
		if err != nil && errors.Is(work.Err(), context.DeadlineExceeded) && ctx.Err() == nil {
			err = &WordPressCopyError{Reason: CopyTooLong}
		}
	}()

	found, err := s.wordPressCopySource(work, from, names)
	if err == nil {
		err = wordPressCopyFitsPlan(to, found.files)
	}
	if err == nil {
		err = s.wordPressCopies.Fits(wordPressCopyNeed(found.files, found.database))
	}
	if err == nil {
		err = s.wordPressCopies.Empty(work, to, in.DBName)
	}
	if err != nil {
		return WordPressCopyResult{}, err
	}

	// What the source closes is closed on the copy before its files come, and
	// nobody gets WordPress's setup page meanwhile.
	if err = s.closeWordPressCopy(work, from, to, actor, in.Reason); err != nil {
		return WordPressCopyResult{}, err
	}
	if err = s.writeSiteFile(work, to, wordPressConfigFile, sitesource.WPConfigClosed, ""); err == nil {
		_, err = s.askHelper(work, to, sitefiles.Request{Op: sitefiles.OpMode, Path: wordPressConfigFile, Mode: "0600"}, nil, nil)
	}
	if err != nil {
		return WordPressCopyResult{}, wordPressCopyFileFailed(err)
	}

	// The database first: a picture added meanwhile is then a file too many in
	// the copy, and never a missing one.
	if err = s.copyWordPressDatabase(work, from, to, found.db, in.DBName); err != nil {
		return WordPressCopyResult{}, err
	}
	unread, err := s.wordPressCopies.Files(work, from, to)
	if err != nil {
		return WordPressCopyResult{}, err
	}
	release()

	domain := to.Account.Domain
	scheme := "http://"
	if in.HTTPS {
		scheme = "https://"
	}
	sources := wordPressCopyNames(found.domains, found.addresses, domain)
	settings := sitesource.WPConfigCopy{Name: in.DBName, User: in.DBUser, Password: in.DBPassword, Host: wpDBHost, Domains: sources, URL: scheme + domain,
		Home: from.Account.Home, CopyHome: to.Account.Home, Closed: true}
	if err = s.writeWordPressCopyConfig(work, to, found.config, settings); err != nil {
		return WordPressCopyResult{}, err
	}
	result := WordPressCopyResult{Unread: unread, Replaced: []WordPressCopyAddress{}}
	if result.Rules, err = s.writeWordPressCopyFiles(work, from, to, sources); err != nil {
		return WordPressCopyResult{}, err
	}
	for _, pass := range wordPressCopyPasses(sources, domain, in.HTTPS, from.Account.Home, to.Account.Home) {
		var n uint64
		err = s.wordPressCopyRun(work, "addresses", func(run context.Context) (err error) {
			n, err = s.wordPressCopies.Replace(run, to, pass)
			return err
		})
		if err != nil {
			return WordPressCopyResult{}, err
		}
		if pass.name == "" {
			continue
		}
		if last := len(result.Replaced) - 1; last < 0 || result.Replaced[last].Name != pass.name {
			result.Replaced = append(result.Replaced, WordPressCopyAddress{Name: pass.name})
		}
		result.Replaced[len(result.Replaced)-1].Count += n
	}
	var done wordPressCopyFound
	err = s.wordPressCopyRun(work, "finish", func(run context.Context) (err error) {
		done, err = s.wordPressCopies.Finish(run, to, in.HTTPS)
		return err
	})
	if err != nil {
		var failed *WordPressCopyError
		if errors.As(err, &failed) && failed.Reason != CopySlowRun {
			return WordPressCopyResult{}, &WordPressCopyError{Reason: CopyCheck, Detail: failed.Detail}
		}
		return WordPressCopyResult{}, err
	}
	if !done.isCopy(in.DBName, domain) {
		return WordPressCopyResult{}, &WordPressCopyError{Reason: CopyCheck, Detail: installDetail([]byte("WordPress answers as " + strings.Join(done.Addresses, " and ")))}
	}
	result.Version = done.Version
	if err = s.openWordPressCopy(work, to); err != nil {
		return WordPressCopyResult{}, err
	}
	settings.Closed = false
	if err = s.writeWordPressCopyConfig(work, to, found.config, settings); err != nil {
		return WordPressCopyResult{}, err
	}
	s.emptySiteCache(work, "restore", to)
	s.mu.Lock()
	to, err = s.recordByID(id)
	s.mu.Unlock()
	if err != nil {
		return WordPressCopyResult{}, err
	}
	result.Revision = to.Account.Revision
	return result, nil
}

// wordPressCopyRun is one WP-CLI run in the copy, which has
// WordPressCopyRunTimeout of the copy's time: what the website's own code
// keeps from ending stops there, and is CopySlowRun with step as its Detail.
func (s *store) wordPressCopyRun(work context.Context, step string, run func(context.Context) error) error {
	limit := WordPressCopyRunTimeout
	if s.wordPressCopyRunLimit > 0 {
		limit = s.wordPressCopyRunLimit
	}
	ctx, cancel := context.WithTimeout(work, limit)
	defer cancel()
	err := run(ctx)
	if err != nil && errors.Is(ctx.Err(), context.DeadlineExceeded) && work.Err() == nil {
		return &WordPressCopyError{Reason: CopySlowRun, Detail: step}
	}
	return err
}

// copyWordPressDatabase runs the database step under the backup lock, as an
// export's: its temporary users and their folder are on the leftover list
// before they are made.
func (s *store) copyWordPressDatabase(ctx context.Context, from, to record, fromDB, toDB string) error {
	s.backupMu.Lock()
	defer s.backupMu.Unlock()
	return s.withLeftover(ctx, []string{fromDB, toDB}, func(l backupLeftover) error {
		return s.wordPressCopies.Database(ctx, from, to, fromDB, toDB, nil, l)
	})
}

// withLeftover runs one step with a staging folder and a temporary user for
// each database, all on the leftover list before they are made. The caller
// holds backupMu.
func (s *store) withLeftover(ctx context.Context, dbs []string, step func(backupLeftover) error) error {
	if err := s.cleanBackupLeftovers(ctx); err != nil {
		return err
	}
	op, err := randomID()
	if err != nil {
		return err
	}
	l := backupLeftover{Op: op, Users: map[string]string{}}
	for _, db := range dbs {
		if l.Users[db], err = restoreUserName(); err != nil {
			return err
		}
	}
	if err = s.recordLeftover(l); err != nil {
		return err
	}
	defer s.finishLeftover(l)
	return step(l)
}

// closeWordPressCopy gives the copy what closes folders of the source: the
// rules of its .htaccess files, which the web server reads from no file, those
// a move brought, and the protected folders and blocked addresses set in the
// panel, with the same users and passwords.
func (s *store) closeWordPressCopy(ctx context.Context, from, to record, actor, reason string) error {
	failed := func(err error) error {
		if errors.Is(err, ErrRecovery) || errors.Is(err, ErrUnavailable) {
			return err
		}
		return &WordPressCopyError{Reason: CopyClose}
	}
	rules, err := s.checkAccess(ctx, from)
	if err != nil {
		return err
	}
	// The copy's own folder was empty at any earlier check of it, also one that
	// began after the source's.
	rules.Public, rules.checked = to.Ownership.Public, time.Now()
	s.mu.Lock()
	err = s.installAccess(ctx, map[string]siteAccess{to.Account.ID: rules}, false)
	kept := sameAccess(s.access[to.Account.ID], rules)
	s.mu.Unlock()
	if err != nil {
		return failed(err)
	}
	if !kept {
		return &WordPressCopyError{Reason: CopyClose}
	}
	// A redirect to the source's own address would send the copy's visitors
	// there.
	moved := recordProtection(from)
	domains, _ := siteNames(from)
	moved.Redirects = slices.DeleteFunc(slices.Clone(moved.Redirects), func(r olsweb.HtaccessRedirect) bool { return sitesource.NamesSite(r.Target, domains) })
	if !moved.empty() {
		if err = s.setSiteFolders(ctx, to.Account.ID, SiteProtection{Folders: moved.Folders, Redirects: moved.Redirects, ErrorPages: moved.ErrorPages, PHPSettings: moved.PHPSettings, PHPFolders: moved.PHPFolders}, actor, reason); err != nil {
			return failed(err)
		}
	}
	own := recordOwnProtection(from)
	if len(own.names()) == 0 && len(own.blocked()) == 0 {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	items, err := s.mutationReady(ctx)
	if err != nil {
		return err
	}
	index := slices.IndexFunc(items, func(r record) bool { return r.Account.ID == to.Account.ID })
	if index < 0 {
		return ErrNotFound
	}
	folders, _ := s.fileFolders(items[index])
	if _, err = s.installProtection(ctx, items, index, own, folders, actor, reason); err != nil {
		return failed(err)
	}
	return nil
}

// openWordPressCopy lets the web server read the copied files and .htaccess
// rules, as the end of a move does.
func (s *store) openWordPressCopy(ctx context.Context, to record) error {
	if err := s.native.GrantWebAccess(ctx, to); err != nil {
		return &WordPressCopyError{Reason: CopyWeb}
	}
	rules, err := s.checkAccess(ctx, to)
	if err != nil {
		return &WordPressCopyError{Reason: CopyWeb}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.installAccess(ctx, map[string]siteAccess{to.Account.ID: rules}, true) != nil {
		return &WordPressCopyError{Reason: CopyWeb}
	}
	return nil
}

// writeWordPressCopyConfig writes the copy's wp-config.php over the one that
// is there, whose mode stays.
func (s *store) writeWordPressCopyConfig(ctx context.Context, to record, source []byte, settings sitesource.WPConfigCopy) error {
	config, err := sitesource.CopyWPConfig(source, settings)
	if err != nil {
		return &WordPressCopyError{Reason: CopySettings}
	}
	_, version, err := s.readSiteFile(ctx, to, wordPressConfigFile)
	if err == nil {
		err = s.writeSiteFile(ctx, to, wordPressConfigFile, config, version)
	}
	return wordPressCopyFileFailed(err)
}

// writeWordPressCopyFiles changes the few files that say where the website is
// for the copy, and puts the plugin that holds its mail in place. both says that
// a rule in .htaccess for the source's address acts on the copy's too.
func (s *store) writeWordPressCopyFiles(ctx context.Context, from, to record, domains []string) (both bool, err error) {
	change := func(path string, with func([]byte) []byte) error {
		was, version, err := s.readSiteFile(ctx, to, path)
		var refused *FileError
		if errors.As(err, &refused) && refused.Code != sitefiles.ErrFailed {
			// There is none, or not one that text can be changed in.
			return nil
		}
		if err != nil {
			return err
		}
		if now := with(was); !bytes.Equal(now, was) {
			err = s.writeSiteFile(ctx, to, path, now, version)
		}
		return err
	}
	home := func(data []byte) []byte {
		return sitesource.CopySitePaths(data, from.Account.Home, to.Account.Home)
	}
	// PHP loads Wordfence's firewall before every page, by its whole path.
	for _, path := range []string{"public_html/.user.ini", "public_html/wordfence-waf.php"} {
		if err = change(path, home); err != nil {
			return false, wordPressCopyFileFailed(err)
		}
	}
	err = change("public_html/.htaccess", func(data []byte) []byte {
		data, both = sitesource.CopyHtaccess(home(data), domains, to.Account.Domain)
		return data
	})
	if err != nil {
		return false, wordPressCopyFileFailed(err)
	}
	_, err = s.askHelper(ctx, to, sitefiles.Request{Op: sitefiles.OpMkdir, Path: wordPressCopyMailFolder}, nil, nil)
	var refused *FileError
	if err != nil && !(errors.As(err, &refused) && refused.Code == sitefiles.ErrExists) {
		return false, wordPressCopyFileFailed(err)
	}
	// A copy of a copy has it already.
	_, version, err := s.readSiteFile(ctx, to, wordPressCopyMailFile)
	if errors.As(err, &refused) && refused.Code == sitefiles.ErrNotFound {
		version, err = "", nil
	}
	if err == nil {
		err = s.writeSiteFile(ctx, to, wordPressCopyMailFile, wordPressCopyMail, version)
	}
	if err != nil {
		return false, wordPressCopyFileFailed(err)
	}
	return both, nil
}

// wordPressCopyFileFailed says what the file helper refused.
func wordPressCopyFileFailed(err error) error {
	var refused *FileError
	if errors.As(err, &refused) {
		return &WordPressCopyError{Reason: CopySettings, Detail: refused.Code}
	}
	return err
}

// readSiteFile reads one text file of a website through the file helper, as
// the website's own user and through no link, with its version.
func (s *store) readSiteFile(ctx context.Context, r record, path string) ([]byte, string, error) {
	var data bytes.Buffer
	version := ""
	_, err := s.askHelper(ctx, r, sitefiles.Request{Op: sitefiles.OpRead, Path: path}, nil, func(a sitefiles.Answer) (io.Writer, error) {
		version = a.File.Version
		return &data, nil
	})
	if err != nil {
		return nil, "", err
	}
	return data.Bytes(), version, nil
}

// writeSiteFile puts one text file in place the same way: a new one without a
// version, else over the one that has it, whose mode stays.
func (s *store) writeSiteFile(ctx context.Context, r record, path string, data []byte, version string) error {
	_, err := s.askHelper(ctx, r, sitefiles.Request{Op: sitefiles.OpWrite, Path: path, Size: int64(len(data)), ExpectedVersion: version}, bytes.NewReader(data), nil)
	return err
}
