package hostaccounts

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// A test copy put live: the live website is filled from its copy. It is
// CopyWordPress the other way round, with the same steps run as the same two
// users, over a website that has content. So the live website answers 503
// while it is filled. The way back is a backup the panel has just made, for its
// files, and its database as it was once it was closed, so that no order is lost
// that came in between; UndoWordPressLive goes back (README, PutWordPressLive).

// WordPressLiveCheckInput asks whether Source can be put live over the account.
// FilesOnly leaves the account's database and uploads alone.
type WordPressLiveCheckInput struct {
	ExpectedRevision uint64 `json:"expected_revision"`
	Source           string `json:"source"`
	SourceRevision   uint64 `json:"source_revision"`
	FilesOnly        bool   `json:"files_only"`
}

// WordPressLiveCheck is what it would do. UpdateDatabase: WordPress will ask to
// update the live database, which the copy's newer WordPress finds too old.
type WordPressLiveCheck struct {
	Version        string `json:"version"`
	NeedBytes      uint64 `json:"need_bytes"`
	UpdateDatabase bool   `json:"update_database"`
}

// WordPressLiveInput fills the account from Source. Backup is the account's own
// snapshot to go back to.
type WordPressLiveInput struct {
	ExpectedRevision uint64 `json:"expected_revision"`
	Source           string `json:"source"`
	SourceRevision   uint64 `json:"source_revision"`
	FilesOnly        bool   `json:"files_only"`
	Backup           string `json:"backup"`
	Reason           string `json:"reason"`
}

// WordPressLiveResult says what changed, as WordPressCopyResult does.
type WordPressLiveResult struct {
	Version        string                 `json:"version"`
	Replaced       []WordPressCopyAddress `json:"replaced"`
	Unread         bool                   `json:"unread"`
	Rules          bool                   `json:"rules"`
	UpdateDatabase bool                   `json:"update_database"`
}

// WordPressLiveUndoInput takes back what PutWordPressLive did with Backup,
// finished or not. Seen is how the website was when that was decided, one of the
// UndoSaw values. People may use one that is open, so what may be replaced on it
// depends on that, and the broker looks at the website itself as it acts.
type WordPressLiveUndoInput struct {
	ExpectedRevision uint64 `json:"expected_revision"`
	Backup           string `json:"backup"`
	Seen             string `json:"seen"`
	Reason           string `json:"reason"`
}

const (
	// UndoUnseen: nobody looked, as with every try the panel makes later. Only a
	// website that is closed, and was not open since, is put back.
	UndoUnseen = ""
	// UndoSawFail: the copy has just gone live and its home page does not answer.
	// That is for the first undo of it, and soon after it went live.
	UndoSawFail = "fail"
	// UndoSawClosed: a person saw it closed, and has it put back if it still is.
	UndoSawClosed = "closed"
	// UndoSawOpen: a person saw it open, and knows that what came to it is lost.
	UndoSawOpen = "open"
)

// WordPressLiveUndoResult: the website is open again, as it was when it was
// closed. Restored is false when PutWordPressLive had changed nothing with that
// backup. FilesFrom: files that were added or changed from then on are not there
// any more. DatabaseFrom: nor is what came into the database from then on, when
// the website had opened with its copy's content. Nil: nothing of it is lost.
// ByRestore is what an ordinary restore of a backup brought back instead: files,
// database or both. What came after that backup is not in it.
type WordPressLiveUndoResult struct {
	Restored     bool       `json:"restored"`
	FilesFrom    *time.Time `json:"files_from,omitempty"`
	DatabaseFrom *time.Time `json:"database_from,omitempty"`
	ByRestore    string     `json:"by_restore,omitempty"`
}

// WordPressLiveStateInput asks how far PutWordPressLive came with Backup. Keep
// says that the website is to stay as it is, filled, or open with a part of its
// copy: the way back is taken away, and nothing undoes it any more.
type WordPressLiveStateInput struct {
	Backup string `json:"backup"`
	Keep   bool   `json:"keep"`
}

// WordPressLiveState is how far it came: LiveNone, or one of the others. Closed:
// its visitors get 503. SeenOpen: it has been open since it was closed, so only a
// person has it put back. Replaced: its files or its database may be the copy's, all
// or some of them; Files and Database say which. A website that is open with
// nothing replaced has no wp-config.php. Busy: something has the website
// at this moment, such as an undo that is not finished. Result is that of a
// PutWordPressLive that ended well, for as long as the website has the whole copy,
// and Undone that of an UndoWordPressLive.
type WordPressLiveState struct {
	State    string                   `json:"state"`
	Closed   bool                     `json:"closed"`
	SeenOpen bool                     `json:"seen_open"`
	Replaced bool                     `json:"replaced"`
	Files    bool                     `json:"files"`
	Database bool                     `json:"database"`
	Busy     bool                     `json:"busy"`
	Result   *WordPressLiveResult     `json:"result,omitempty"`
	Undone   *WordPressLiveUndoResult `json:"undone,omitempty"`
}

const (
	LiveNone    = ""        // nothing was changed with that backup
	LiveFilling = "filling" // not finished, or stopped halfway
	LiveDone    = "live"    // the copy is live, and can be undone
	LiveKept    = "kept"    // it is, and stays
	LiveUndone  = "undone"  // the website is what it was
)

// More reasons of a WordPressCopyError, when a copy is put live. Up to CopyWait
// nothing was changed.
const (
	CopyBackup  = "backup"  // the backup is not one of the live website's, is too old, or lacks its database
	CopyAddress = "address" // the live WordPress's address is not one of its website's names
	CopyPrefix  = "prefix"  // the two name their tables differently
	CopyLocked  = "locked"  // the website's own user may not write in one of its folders (Detail: which)
	CopyOlder   = "older"   // files only: the copy's WordPress is older than the live database
	CopyWait    = "wait"    // backups and restores held the backup lock for all of wordPressLiveWait
	CopyClear   = "clear"   // the live website's files could not be taken away
)

var wordPressLiveReasons = slices.Concat(wordPressCopyReasons, []string{CopyBackup, CopyAddress, CopyPrefix, CopyLocked, CopyOlder, CopyWait, CopyClear})

// WordPressLiveService is implemented by the client; the broker serves it from
// the store.
type WordPressLiveService interface {
	CheckWordPressLive(ctx context.Context, id string, in WordPressLiveCheckInput, actor string) (WordPressLiveCheck, error)
	PutWordPressLive(ctx context.Context, id string, in WordPressLiveInput, actor string) (WordPressLiveResult, error)
	UndoWordPressLive(ctx context.Context, id string, in WordPressLiveUndoInput, actor string) (WordPressLiveUndoResult, error)
	WordPressLiveState(ctx context.Context, id string, in WordPressLiveStateInput, actor string) (WordPressLiveState, error)
}

// wordPressLiveBackupAge is how old the backup may be: the panel makes it just
// before, and others can wait for the backup storage at the same time.
const wordPressLiveBackupAge = 24 * time.Hour

const (
	// wordPressLiveWait is how long PutWordPressLive waits for the backup lock,
	// while the website is open and nothing is held.
	wordPressLiveWait = time.Hour
	// WordPressLiveTimeout bounds PutWordPressLive, that wait included.
	WordPressLiveTimeout = wordPressLiveWait + WordPressCopyTimeout
	// wordPressLiveSettle is what a page that was asked for before the website
	// was closed has to end, before the database is kept.
	wordPressLiveSettle = 5 * time.Second
	// wordPressLiveFileWait is how long a run of the file manager may go on
	// before it holds up a copy that is put live.
	wordPressLiveFileWait = 5 * time.Second
	// wordPressLiveFresh is how long after it began an unfinished one has the
	// backup lock kept for it. The panel has given up by then.
	wordPressLiveFresh = 8 * time.Hour
	// wordPressLiveOld is how long a website that people use again, with a part
	// of its copy, keeps its way back.
	wordPressLiveOld = 30 * 24 * time.Hour
)

// wordPressLiveRecord is the last time a copy was put live over an account, in
// the backup bucket under wordPressLiveKey. It is written before the website is
// closed, and again before each thing that going back must know of.
type wordPressLiveRecord struct {
	Source    string `json:"source"`
	Backup    string `json:"backup"`
	FilesOnly bool   `json:"files_only"`
	Database  string `json:"database"`
	Uploads   string `json:"uploads"`
	// Own are those of wordPressLiveOwn the live website had.
	Own []string `json:"own"`
	// Taken is when the backup was begun, and Need what public_html took.
	Taken time.Time `json:"taken"`
	Need  uint64    `json:"need"`
	// Tables and Files: its tables, its files may be others than its own. Both
	// are set before the first of them is touched.
	Tables bool `json:"tables"`
	Files  bool `json:"files"`
	// Changed: some of its files are newer than the backup.
	Changed bool `json:"changed"`
	// Opened is when it opened with the copy's content, or the earliest moment
	// that can have been; zero before that.
	Opened time.Time `json:"opened"`
	// SeenOpen is when somebody saw it open, or opened it, since it was closed.
	// Nothing puts it back by itself from then on. Closing it makes it zero.
	SeenOpen time.Time `json:"seen_open"`
	// ByRestore is what an ordinary restore brought back: files or database.
	ByRestore string                   `json:"by_restore,omitempty"`
	Result    *WordPressLiveResult     `json:"result,omitempty"`
	Undone    *WordPressLiveUndoResult `json:"undone,omitempty"`
	// State is one of WordPressLiveState's.
	State  string    `json:"state"`
	Actor  string    `json:"actor"`
	Reason string    `json:"reason"`
	At     time.Time `json:"at"`
}

const wordPressLivePrefix = "live:"

func wordPressLiveKey(id string) string { return wordPressLivePrefix + id }

// unsettled: going back can still be asked for, soon.
func (r wordPressLiveRecord) unsettled() bool {
	return (r.State == LiveFilling || r.State == LiveDone) && time.Since(r.At) < wordPressLiveFresh
}

// whole: nothing of the website is its copy's: nothing was replaced yet, or all
// of it was put back. Once it is open, only the end is not written down.
func (r wordPressLiveRecord) whole() bool {
	return r.State == LiveFilling && !r.Tables && !r.Files
}

// left: nobody said that the copy is to stay, and people have used the website
// for so long that nothing takes it back any more.
func (r wordPressLiveRecord) left() bool {
	if r.State == LiveFilling {
		return !r.SeenOpen.IsZero() && time.Since(r.SeenOpen) > wordPressLiveOld
	}
	return r.State == LiveDone && !r.unsettled()
}

// lost is what going back from here cannot bring back.
func (r wordPressLiveRecord) lost() *WordPressLiveUndoResult {
	out := &WordPressLiveUndoResult{Restored: true}
	opened := !r.Opened.IsZero()
	switch {
	case r.Files && r.Changed:
		out.FilesFrom = &r.Taken
	case r.Files && opened:
		out.FilesFrom = &r.Opened
	}
	if r.Tables && opened {
		out.DatabaseFrom = &r.Opened
	}
	return out
}

// mayUndo: what an undo that comes with seen may do to the website, closed or not.
// done: no undo of the copy that is live was asked for before.
func (r wordPressLiveRecord) mayUndo(seen string, closed, done bool) bool {
	switch {
	case seen == UndoSawOpen:
		return true
	case closed && (seen == UndoSawClosed || r.SeenOpen.IsZero()):
		return true
	}
	return seen == UndoSawFail && done && r.justLive()
}

// justLive: the copy went live so short a time ago that hardly anybody used it.
func (r wordPressLiveRecord) justLive() bool { return time.Since(r.Opened) < liveLockKept }

// keep are the folders that stay when its files are put back.
func (r wordPressLiveRecord) keep() []string {
	if r.FilesOnly {
		return []string{r.Uploads}
	}
	return nil
}

// sawOpen: a website that was to stay closed until it was whole is open, by a
// restore or by hand. Nobody knows since when, so what may be lost is counted
// from the earliest moment it can have been.
func (r *wordPressLiveRecord) sawOpen() {
	if r.SeenOpen.IsZero() {
		r.SeenOpen = time.Now().UTC()
	}
	if r.Opened.IsZero() {
		r.Opened = r.At
	}
}

// reopened counts again what is lost of a website that has been open.
func (r *wordPressLiveRecord) reopened() {
	before := r.Undone
	r.sawOpen()
	r.Undone = r.lost()
	if before != nil {
		r.Undone.FilesFrom = earlier(r.Undone.FilesFrom, before.FilesFrom)
		r.Undone.DatabaseFrom = earlier(r.Undone.DatabaseFrom, before.DatabaseFrom)
	}
}

// restored says what an ordinary restore brought back, in place of what is lost
// of that part: the restore's own backup says that.
func (r wordPressLiveRecord) restored() {
	if r.Undone == nil || r.ByRestore == "" {
		return
	}
	r.Undone.ByRestore = r.ByRestore
	if r.ByRestore != restoredDatabase {
		r.Undone.FilesFrom = nil
	}
	if r.ByRestore != restoredFiles {
		r.Undone.DatabaseFrom = nil
	}
}

// What WordPressLiveUndoResult.ByRestore can be.
const (
	restoredFiles    = "files"
	restoredDatabase = "database"
	restoredBoth     = "both"
)

func earlier(a, b *time.Time) *time.Time {
	if a == nil || b != nil && b.Before(*a) {
		return b
	}
	return a
}

// wordPressLiveKept are the options of the live website that stay its own, as
// its database has them.
type wordPressLiveKept struct {
	Home    string `json:"home"`
	SiteURL string `json:"siteurl"`
	Public  string `json:"blog_public"`
}

// wordPressLiveOwn are the files at the top of public_html that say where a
// website is, or are read before every page. They go over one by one, with the
// address and the home changed, and the live website's stay until then.
var wordPressLiveOwn = []string{"wordfence-waf.php", ".user.ini", ".htaccess"}

// wordPressLiveDoor are the files every request of a closed website goes
// through to its wp-config.php, which answers 503. They stay until the copy's
// take their place.
var wordPressLiveDoor = []string{"index.php", "wp-blog-header.php", "wp-load.php"}

// wordPressLiveStays are the live website's own, which its copy never had or
// which hold for its name or its database: they stay, and the copy's are left.
var wordPressLiveStays = []string{".well-known", "wp-content/wflogs"}

// wordPressLiveDropIns go with the live website's caches, and stay with them.
var wordPressLiveDropIns = []string{"wp-content/advanced-cache.php", "wp-content/object-cache.php", "wp-content/debug.log"}

const wordPressCopyMailName = "wp-content/mu-plugins/sifruno-test-copy.php"

// wordPressLiveLeft is what the files of a copy are put live without, beside
// what every copy leaves out (wordPressCopyLeft).
func wordPressLiveLeft(keep []string) []string {
	return slices.Concat(wordPressLiveOwn, wordPressLiveStays, []string{wordPressCopyMailName}, keep)
}

// wordPressLiveStay are find's tests for what Clear leaves. A pattern of -path
// matches a / too, so a folder's pattern takes in all below it.
func wordPressLiveStay(public string, keep []string) []string {
	var args []string
	for _, name := range slices.Concat(wordPressLiveOwn, wordPressLiveDoor, wordPressLiveDropIns, []string{"wp-config*", ".wp-config*"}) {
		args = append(args, "!", "-path", public+"/"+name)
	}
	for _, name := range slices.Concat(wordPressLiveStays, keep) {
		args = append(args, "!", "-path", public+"/"+name, "!", "-path", public+"/"+name+"/*")
	}
	for _, name := range wordPressCopyLeftBelow {
		args = append(args, "!", "-name", name)
	}
	return args
}

// wordPressLiveClearArgs are the two runs of Clear: everything that is not a
// folder, then the folders that are empty by then, the deepest first.
func wordPressLiveClearArgs(public string, keep []string) [][]string {
	stay := wordPressLiveStay(public, keep)
	return [][]string{
		slices.Concat([]string{public, "-xdev", "-mindepth", "1", "!", "-type", "d"}, stay, []string{"-delete"}),
		slices.Concat([]string{public, "-xdev", "-mindepth", "1", "-type", "d", "-empty"}, stay, []string{"-delete"}),
	}
}

// wordPressLiveFreedArgs lists the blocks of 512 bytes of every file the first
// run of Clear deletes, one number on a line. A file with a second name is left
// out: it may stay under that one.
func wordPressLiveFreedArgs(public string, keep []string) []string {
	return slices.Concat([]string{public, "-xdev", "-mindepth", "1", "!", "-type", "d", "-links", "1"}, wordPressLiveStay(public, keep), []string{"-printf", "%b\\n"})
}

// wordPressLiveLockedArgs finds a folder its own user may not write in.
func wordPressLiveLockedArgs(public string) []string {
	return []string{public, "-xdev", "-type", "d", "!", "-writable", "-print", "-quit"}
}

// wordPressLiveNewerArgs finds a file, other than what changes by itself or
// stays, that was added or changed since.
func wordPressLiveNewerArgs(public string, since time.Time, keep []string) []string {
	args := []string{public, "-xdev", "-mindepth", "1", "!", "-type", "d", "-newerct", "@" + strconv.FormatInt(since.Unix(), 10), "!", "-path", public + "/wp-config.php", "!", "-path", public + "/wp-content/debug.log"}
	for _, name := range slices.Concat(wordPressLiveStays, []string{"wp-content/cache", "wp-content/litespeed"}, keep) {
		args = append(args, "!", "-path", public+"/"+name, "!", "-path", public+"/"+name+"/*")
	}
	return append(args, "-print", "-quit")
}

// maxUploadLinks bounds what is read of the links in an uploads folder.
const maxUploadLinks = 1 << 20

// wordPressLiveLinkArgs finds the links on the way to folder, folder itself
// among them, and below it, each with where it leads. It goes into no other
// folder of public_html.
func wordPressLiveLinkArgs(public, folder string) []string {
	args := []string{public, "-xdev", "-mindepth", "1", "("}
	at := ""
	for _, part := range strings.Split(folder, "/") {
		at += "/" + part
		args = append(args, "!", "-path", public+at)
	}
	return append(args, "!", "-path", public+"/"+folder+"/*", "-prune", ")", "-o", "-type", "l", "-printf", "%p\\0%l\\0")
}

// uploadLinkAway is the first of those links that leads out of folder, or to all
// of it; empty when there is none. What a link leads to is read as text, so one
// that goes through another link is told by that one.
func uploadLinkAway(links, folder string) string {
	names := strings.Split(links, "\x00")
	for i := 0; i+1 < len(names); i += 2 {
		at, to := names[i], names[i+1]
		if !path.IsAbs(to) {
			to = path.Join(path.Dir(at), to)
		}
		if !strings.HasPrefix(path.Clean(to), folder+"/") {
			return at
		}
	}
	return ""
}

// wordPressLiveStateArgs reads what the live WordPress keeps, without its plugins
// and theme. With set it puts those options back first: straight into the
// table, because what wp-config.php says of an address hides what the table
// has from update_option. set's text goes as base64, so none of it is PHP.
func wordPressLiveStateArgs(r record, set *wordPressLiveKept) []string {
	change := ""
	if set != nil {
		text, _ := json.Marshal(set)
		change = `
foreach (json_decode(base64_decode('` + base64.StdEncoding.EncodeToString(text) + `'), true) as $name => $value) {
  $wpdb->update($wpdb->options, array('option_value' => $value), array('option_name' => $name));
}`
	}
	return []string{wordPressCopyHost(r.Account.Domain), "eval", `global $wpdb;` + change + `
wp_cache_flush();
$own = array();
foreach (array('home', 'siteurl', 'blog_public') as $name) {
  $own[$name] = (string) $wpdb->get_var($wpdb->prepare("SELECT option_value FROM $wpdb->options WHERE option_name = %s", $name));
}
$uploads = wp_upload_dir(null, false);
echo "\n` + wordPressCopyMark + `", json_encode(array(
  'version' => $GLOBALS['wp_version'], 'db_name' => DB_NAME, 'prefix' => $wpdb->prefix, 'kept' => $own,
  'timed' => !(defined('DISABLE_WP_CRON') && DISABLE_WP_CRON), 'held' => is_file(WPMU_PLUGIN_DIR . '/sifruno-test-copy.php'),
  'uploads' => $uploads['basedir'], 'db_code' => (int) $GLOBALS['wp_db_version'], 'db_version' => (int) get_option('db_version'),
  'addresses' => array(home_url(), site_url()),
)), "\n";`, "--skip-plugins", "--skip-themes"}
}

// sameLive reports whether the filled website is the live one still: its own
// database, addresses and answer to search engines, its timed jobs and mail as
// they were.
func (f wordPressCopyFound) sameLive(was wordPressCopyFound) bool {
	return f.DBName == was.DBName && f.Prefix == was.Prefix && f.Kept == was.Kept && f.Timed == was.Timed && f.Held == was.Held && slices.Equal(f.Addresses, was.Addresses)
}

// wordPressLiveAddress is the live WordPress's own address, when it is one of
// its website's names.
func wordPressLiveAddress(f wordPressCopyFound, domains []string) (host string, https, ok bool) {
	if len(f.Addresses) == 0 {
		return "", false, false
	}
	u, err := url.Parse(f.Addresses[0])
	if err != nil || u.Port() != "" || u.Scheme != "http" && u.Scheme != "https" {
		return "", false, false
	}
	host = strings.ToLower(u.Hostname())
	known := validDomain(host) && slices.ContainsFunc(domains, func(d string) bool { return domainKey(d) == domainKey(host) })
	return host, u.Scheme == "https", known
}

var uploadsPattern = regexp.MustCompile(`^[A-Za-z0-9_-][A-Za-z0-9._ -]*(/[A-Za-z0-9_-][A-Za-z0-9._ -]*)*$`)

// wordPressLiveUploads is the folder of uploads inside public_html, where it can
// be told apart from plugins and themes and holds no character that a pattern
// of tar or find reads in another way.
func wordPressLiveUploads(basedir, public string) (string, bool) {
	rel, inside := strings.CutPrefix(path.Clean(basedir), public+"/")
	if !inside || len(rel) > 255 || !uploadsPattern.MatchString(rel) {
		return "", false
	}
	for _, code := range []string{"wp-content/plugins", "wp-content/themes", "wp-content/mu-plugins", "wp-admin", "wp-includes"} {
		if rel == code || strings.HasPrefix(code+"/", rel+"/") || strings.HasPrefix(rel, code+"/") {
			return "", false
		}
	}
	return rel, true
}

func validWordPressLiveCheck(in WordPressLiveCheckInput, id string) bool {
	return in.ExpectedRevision != 0 && in.SourceRevision != 0 && idPattern.MatchString(in.Source) && in.Source != id
}

func (in WordPressLiveInput) check() WordPressLiveCheckInput {
	return WordPressLiveCheckInput{ExpectedRevision: in.ExpectedRevision, Source: in.Source, SourceRevision: in.SourceRevision, FilesOnly: in.FilesOnly}
}

func validWordPressLive(in WordPressLiveInput, id string) bool {
	return validWordPressLiveCheck(in.check(), id) && snapshotIDPattern.MatchString(in.Backup) && validText(in.Reason, 500)
}

func validWordPressLiveState(in WordPressLiveStateInput) bool {
	return snapshotIDPattern.MatchString(in.Backup)
}

func validWordPressLiveUndo(in WordPressLiveUndoInput) bool {
	return in.ExpectedRevision != 0 && snapshotIDPattern.MatchString(in.Backup) && validText(in.Reason, 500) &&
		slices.Contains([]string{UndoUnseen, UndoSawFail, UndoSawClosed, UndoSawOpen}, in.Seen)
}
