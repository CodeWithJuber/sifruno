package hostaccounts

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// A test copy of a website's WordPress. The panel makes the copy's account,
// website and database as it makes any new website's; CopyWordPress then
// fills them from the source. The source's files and database are read with
// the source user's rights and written with the copy user's, each step as one
// of them, so neither owner can reach past their own website through what the
// other one put there (README, CopyWordPress).

// WordPressCopyCheckInput asks whether a website's WordPress can be copied.
type WordPressCopyCheckInput struct {
	ExpectedRevision uint64 `json:"expected_revision"`
}

// WordPressCopyCheck is a WordPress that can be copied now: its version, what
// it takes, and what a copy needs free on the server at most, with the dump of
// the database that is there for a while.
type WordPressCopyCheck struct {
	Version       string `json:"version"`
	FilesBytes    uint64 `json:"files_bytes"`
	DatabaseBytes uint64 `json:"database_bytes"`
	NeedBytes     uint64 `json:"need_bytes"`
}

// WordPressCopyInput fills the account it goes to, a live website with an
// empty public_html, from Source's WordPress. The database and its user are
// made and empty. HTTPS says how the copy is opened.
type WordPressCopyInput struct {
	ExpectedRevision uint64 `json:"expected_revision"`
	Source           string `json:"source"`
	SourceRevision   uint64 `json:"source_revision"`
	HTTPS            bool   `json:"https"`
	DBName           string `json:"db_name"`
	DBUser           string `json:"db_user"`
	DBPassword       string `json:"db_password"`
	Reason           string `json:"reason"`
}

// WordPressCopyResult says what the copy changed. Revision is the copy
// account's; the source's stays.
type WordPressCopyResult struct {
	Revision uint64                 `json:"revision"`
	Version  string                 `json:"version"`
	Replaced []WordPressCopyAddress `json:"replaced"`
	// Unread: files that the website's own user may not read were left out.
	Unread bool `json:"unread"`
	// Rules: a rule in .htaccess for the source's address acts on the copy's
	// address too.
	Rules bool `json:"rules"`
}

// WordPressCopyAddress is one name of the source and how many places of the
// database had it.
type WordPressCopyAddress struct {
	Name  string `json:"name"`
	Count uint64 `json:"count"`
}

// WordPressCopyError says why there is no copy. Detail is what a program said
// (installDetail's form), for people only. Need and Free are bytes, for the two
// space reasons.
type WordPressCopyError struct {
	Reason string `json:"reason"`
	Detail string `json:"detail"`
	Need   uint64 `json:"need,omitempty"`
	Free   uint64 `json:"free,omitempty"`
	// Live: when a copy is put live, the reason is about the live website and
	// not about its copy.
	Live bool `json:"live,omitempty"`
}

func (e *WordPressCopyError) Error() string { return "no WordPress copy was made: " + e.Reason }

// The reasons of a WordPressCopyError. Up to CopyPlanSpace nothing was made or
// changed; CheckWordPressCopy has no others.
const (
	CopyNotWordPress = "not_wordpress" // no WordPress in public_html
	CopyConfig       = "config"        // wp-config.php is not in public_html, or sets what must change in a way this cannot change
	CopyMultisite    = "multisite"     // a network of websites
	CopyStart        = "start"         // WordPress stopped with an error
	CopySlow         = "slow"          // WordPress was not ready in time
	CopyPlace        = "place"         // its plugins, themes or uploads are not in public_html
	CopyDatabase     = "database"      // its database is not one of this website's on this server
	CopyObjects      = "objects"       // its database has views, triggers, routines or events (Detail: which)
	CopyContainer    = "container"     // an app in a container answers for the website
	CopyPasswords    = "passwords"     // a folder keeps the password of the server the website came from
	CopyServerSpace  = "server_space"  // the server's disk has too little room
	CopyPlanSpace    = "plan_space"    // the files do not fit the copy's disk limit

	CopyNotEmpty  = "not_empty" // the copy's folder or database is not empty
	CopyClose     = "close"     // the source's protected folders could not be set on the copy
	CopyDump      = "dump"      // the source's database could not be read
	CopyLoad      = "load"      // it could not be put into the copy's
	CopyFiles     = "files"     // the files could not be copied
	CopySettings  = "settings"  // wp-config.php or the mail plugin could not be written
	CopyAddresses = "addresses" // the addresses in the database could not be changed
	CopyCheck     = "check"     // the copy's WordPress does not start as the copy
	CopyWeb       = "web"       // the web server could not take the copy's rules

	CopySlowDump = "slow_dump" // a statement of the dump ran past WordPressCopyDumpStatement: a table stayed locked, or took that long to read
	CopySlowRun  = "slow_run"  // a WP-CLI run in the copy ran past WordPressCopyRunTimeout (Detail: addresses or finish)
	CopyTooLong  = "too_long"  // the whole copy ran past WordPressCopyTimeout
)

var wordPressCopyReasons = []string{CopyNotWordPress, CopyConfig, CopyMultisite, CopyStart, CopySlow, CopyPlace, CopyDatabase, CopyObjects, CopyContainer, CopyPasswords, CopyServerSpace, CopyPlanSpace,
	CopyNotEmpty, CopyClose, CopyDump, CopyLoad, CopyFiles, CopySettings, CopyAddresses, CopyCheck, CopyWeb, CopySlowDump, CopySlowRun, CopyTooLong}

// WordPressCopyService is implemented by the client; the broker serves it from
// the store.
type WordPressCopyService interface {
	CheckWordPressCopy(ctx context.Context, id string, in WordPressCopyCheckInput, actor string) (WordPressCopyCheck, error)
	CopyWordPress(ctx context.Context, id string, in WordPressCopyInput, actor string) (WordPressCopyResult, error)
}

const (
	// wordPressCopyAskTimeout bounds one WP-CLI run that only asks.
	wordPressCopyAskTimeout = time.Minute
	// wordPressCopyCheckTimeout bounds the whole check: that run, and the
	// sizes of some hundred thousand files on a slow disk.
	wordPressCopyCheckTimeout = 8 * time.Minute
	// WordPressCopyTimeout bounds the whole copy. Files and dump go at the
	// disk's speed; the search through a large database takes longest.
	WordPressCopyTimeout = 3 * time.Hour
	// WordPressCopyRunTimeout bounds each WP-CLI run in the copy: one pass
	// through its database, and the last run that makes it a copy. WP-CLI
	// loads the website's must-use plugins and wp-config.php whatever
	// --skip-plugins says, so the source's own code runs in each.
	WordPressCopyRunTimeout = 15 * time.Minute
	// WordPressCopyDumpStatement bounds each statement of the source's dump,
	// the wait for a table that the website's own code holds locked included.
	WordPressCopyDumpStatement = 10 * time.Minute
	maxWordPressCopySays       = 64 << 10
)

// wordPressCopyMail is the must-use plugin that holds the copy's mail.
//
//go:embed wordpress_copy_mail.php
var wordPressCopyMail []byte

const (
	wordPressCopyMailFolder = "public_html/wp-content/mu-plugins"
	wordPressCopyMailFile   = wordPressCopyMailFolder + "/sifruno-test-copy.php"
	wordPressConfigFile     = "public_html/wp-config.php"
)

// wordPressCopyLeft are the files at the top of public_html a copy leaves out,
// as tar reads them from there: every wp-config* there, the source's own
// wp-config.php with its password and an editor's or a plugin's old one (the
// copy gets a wp-config.php of its own, written from the source's); the page
// and object caches and their drop-ins, which would answer with the source's
// pages or share its cache; and WordPress's own error log. A sign-in of the
// panel's is good for one visit of the source.
var wordPressCopyLeft = []string{"wp-config*", ".wp-config*", "sifruno-login-*.php", "wp-content/cache", "wp-content/litespeed", "wp-content/advanced-cache.php", "wp-content/object-cache.php", "wp-content/debug.log"}

// wordPressCopyLeftBelow are names a copy leaves out in every folder below the
// top too: a wp-config.php, and what an editor or a plugin kept of one, holds
// the source's database password, and only the top one is written for the
// copy. A WordPress in a folder below public_html comes without its settings.
// wp-config-sample.php, which has none, stays.
var wordPressCopyLeftBelow = []string{"wp-config.php*", ".wp-config.php*", "wp-config*.bak", "wp-config*.old", "wp-config*.orig", "wp-config*.save"}

// wordPressCopyPackArgs reads public_html as tar to standard output. A name
// with a link in it stays a link; a file the user may not read is left out with
// a warning. tar takes --anchored and --no-anchored for the --exclude options
// after them.
// more are further names at the top that stay behind.
func wordPressCopyPackArgs(public string, more ...string) []string {
	args := []string{"--create", "--file=-", "--directory=" + public, "--format=gnu", "--sparse", "--one-file-system", "--ignore-failed-read", "--wildcards", "--no-wildcards-match-slash", "--anchored"}
	for _, left := range slices.Concat(wordPressCopyLeft, more) {
		args = append(args, "--exclude=./"+left)
	}
	args = append(args, "--no-anchored")
	for _, left := range wordPressCopyLeftBelow {
		args = append(args, "--exclude="+left)
	}
	return append(args, "--", ".")
}

// wordPressCopyUnpackArgs writes that into the copy's public_html, which keeps
// its own mode and the web server's access.
func wordPressCopyUnpackArgs(public string) []string {
	return []string{"--extract", "--file=-", "--directory=" + public, "--no-same-owner", "--same-permissions", "--no-overwrite-dir", "--delay-directory-restore"}
}

// wordPressCopySizeArgs is what the files take on the disk, which is what a
// disk limit counts. du matches a pattern without a / at the end of any path.
// left are names at the top that stay behind too.
func wordPressCopySizeArgs(public string, left ...string) []string {
	args := []string{"--summarize", "--block-size=1", "--one-file-system"}
	for _, left := range slices.Concat(wordPressCopyLeft, left) {
		args = append(args, "--exclude="+public+"/"+left)
	}
	for _, left := range wordPressCopyLeftBelow {
		args = append(args, "--exclude="+left)
	}
	return append(args, "--", public)
}

var wordPressCopySizePattern = regexp.MustCompile(`(?m)^([0-9]{1,18})\t/`)

// databaseSizeSQL is what the database's tables take.
func databaseSizeSQL(db string) string {
	return "SELECT COALESCE(SUM(DATA_LENGTH+INDEX_LENGTH),0) FROM information_schema.TABLES WHERE TABLE_SCHEMA=" + sqlString(db) + ";\n"
}

// databaseTablesSQL is how many tables it has.
func databaseTablesSQL(db string) string {
	return "SELECT COUNT(*) FROM information_schema.TABLES WHERE TABLE_SCHEMA=" + sqlString(db) + ";\n"
}

// wordPressCopyMark begins the one line of WP-CLI's output that is read.
const wordPressCopyMark = "sifruno-copy:"

// wordPressCopyHost gives WP-CLI the website's own domain as the host of the
// request, as the sign-in does (wordPressLoginArgs).
func wordPressCopyHost(domain string) string {
	return "--exec=$_SERVER['HTTP_HOST'] = $_SERVER['SERVER_NAME'] = '" + domain + "';"
}

// wordPressCopyAskArgs asks the source's WordPress about itself, without its
// plugins and theme. It changes nothing.
func wordPressCopyAskArgs(r record) []string {
	return []string{wordPressCopyHost(r.Account.Domain), "eval", `global $wpdb;
$real = function ($path) { $found = realpath($path); return $found === false ? '' : $found; };
$root = $real('` + r.Account.PublicHTML + `');
$uploads = wp_upload_dir(null, false);
$inside = $real(ABSPATH) === $root && $real(WP_CONTENT_DIR) === $root . '/wp-content' && WPMU_PLUGIN_DIR === WP_CONTENT_DIR . '/mu-plugins' && !is_link(WP_CONTENT_DIR) && !is_link(WPMU_PLUGIN_DIR);
foreach (array(WP_PLUGIN_DIR, get_theme_root(), $uploads['basedir']) as $folder) {
  if (file_exists($folder) && strpos($real($folder) . '/', $root . '/') !== 0) { $inside = false; }
}
echo "\n` + wordPressCopyMark + `", json_encode(array(
  'version' => $GLOBALS['wp_version'], 'multisite' => is_multisite(), 'inside' => $inside,
  'db_name' => DB_NAME, 'db_host' => DB_HOST,
  'addresses' => array_merge(array(home_url(), site_url()), $wpdb->get_col("SELECT option_value FROM $wpdb->options WHERE option_name IN ('home', 'siteurl')")),
)), "\n";`, "--skip-plugins", "--skip-themes"}
}

// wordPressCopyFinishArgs sets what makes the copy a copy and says what it is
// then: search engines stay out, and its address is its own, whatever the
// options said. The cache is emptied last.
func wordPressCopyFinishArgs(domain string, https bool) []string {
	scheme := "http"
	if https {
		scheme = "https"
	}
	return []string{wordPressCopyHost(domain), "eval", `global $wpdb;
update_option('blog_public', '0');
foreach (array('home', 'siteurl') as $name) {
  $was = (string) $wpdb->get_var($wpdb->prepare("SELECT option_value FROM $wpdb->options WHERE option_name = %s", $name));
  if (strpos($was . '/', '` + scheme + `://` + domain + `/') !== 0) { update_option($name, '` + scheme + `://` + domain + `' . rtrim((string) parse_url($was, PHP_URL_PATH), '/')); }
}
wp_cache_flush();
echo "\n` + wordPressCopyMark + `", json_encode(array(
  'version' => $GLOBALS['wp_version'], 'db_name' => DB_NAME, 'public' => (string) get_option('blog_public'),
  'timed' => !(defined('DISABLE_WP_CRON') && DISABLE_WP_CRON), 'mail' => has_filter('pre_wp_mail') === false,
  'addresses' => array(home_url(), site_url()),
)), "\n";`, "--skip-plugins", "--skip-themes"}
}

// wordPressCopyFound is what WordPress said of itself: the website's own code
// ran in it, so it is a claim of the website's user, about that user's own
// website.
type wordPressCopyFound struct {
	Version   string   `json:"version"`
	Multisite bool     `json:"multisite"`
	Inside    bool     `json:"inside"`
	DBName    string   `json:"db_name"`
	DBHost    string   `json:"db_host"`
	Public    string   `json:"public"`
	Timed     bool     `json:"timed"`
	Mail      bool     `json:"mail"`
	Addresses []string `json:"addresses"`

	// The rest is asked only when a copy is put live (wordPressLiveStateArgs).
	Kept      wordPressLiveKept `json:"kept"`
	Prefix    string            `json:"prefix"`
	Held      bool              `json:"held"`
	Uploads   string            `json:"uploads"`
	DBCode    uint64            `json:"db_code"`
	DBVersion uint64            `json:"db_version"`
}

// readWordPressCopy reads one of those two runs.
func readWordPressCopy(stdout []byte, code int, stderr []byte) (wordPressCopyFound, error) {
	if code != 0 {
		if bytes.Contains(stderr, []byte("does not seem to be a WordPress")) || bytes.Contains(stderr, []byte("The site you have requested is not installed")) {
			return wordPressCopyFound{}, &WordPressCopyError{Reason: CopyNotWordPress}
		}
		return wordPressCopyFound{}, &WordPressCopyError{Reason: CopyStart, Detail: wpcliError(stderr)}
	}
	if at := bytes.LastIndex(stdout, []byte("\n"+wordPressCopyMark)); at >= 0 {
		line, _, _ := bytes.Cut(stdout[at+1+len(wordPressCopyMark):], []byte("\n"))
		var said wordPressCopyFound
		if json.Unmarshal(line, &said) == nil && wpVersionPattern.MatchString(said.Version) {
			return said, nil
		}
	}
	return wordPressCopyFound{}, &WordPressCopyError{Reason: CopyStart, Detail: "WordPress, or something added to it, ended WP-CLI before it answered"}
}

// wordPressCopyNames are the names whose addresses change: the source's domain
// and aliases and the host of WordPress's own address, each with and without
// www, none of them the copy's. A longer name comes first, and before all a
// name the copy's own begins with, so that no later pass finds what an earlier
// one wrote.
func wordPressCopyNames(domains, addresses []string, copied string) []string {
	for _, address := range addresses {
		if u, err := url.Parse(address); err == nil {
			domains = append(domains, strings.ToLower(u.Hostname()))
		}
	}
	var names []string
	for _, d := range domains {
		if !validDomain(d) || domainKey(d) == domainKey(copied) {
			continue
		}
		for _, name := range []string{"www." + domainKey(d), domainKey(d)} {
			if validDomain(name) && !slices.Contains(names, name) {
				names = append(names, name)
			}
		}
	}
	slices.SortFunc(names, func(a, b string) int {
		if first := strings.HasPrefix(copied, a); first != strings.HasPrefix(copied, b) {
			if first {
				return -1
			}
			return 1
		}
		if len(a) != len(b) {
			return len(b) - len(a)
		}
		return strings.Compare(a, b)
	})
	return names
}

// wordPressCopyPass is one search through the copy's database. Name is the
// source's name it counts for, or empty.
type wordPressCopyPass struct{ name, from, to string }

// wordPressCopyPasses change every address of the source to the copy's, as
// text, as JSON writes it and as an address in an address, then http to https
// (or back) where the source had the other one, then the path of the home.
func wordPressCopyPasses(names []string, copied string, https bool, home, copyHome string) []wordPressCopyPass {
	var passes []wordPressCopyPass
	slashes := []string{"//", `\/\/`, "%2F%2F"}
	for _, name := range names {
		for _, s := range slashes {
			passes = append(passes, wordPressCopyPass{name, s + name, s + copied})
		}
	}
	scheme, other := "http", "https"
	if https {
		scheme, other = other, scheme
	}
	for i, colon := range []string{":", ":", "%3A"} {
		passes = append(passes, wordPressCopyPass{"", other + colon + slashes[i] + copied, scheme + colon + slashes[i] + copied})
	}
	json := func(path string) string { return strings.ReplaceAll(path, "/", `\/`) }
	return append(passes, wordPressCopyPass{"", home + "/", copyHome + "/"}, wordPressCopyPass{"", json(home + "/"), json(copyHome + "/")})
}

// wordPressCopyPassArgs is one pass, over the tables of the copy's own
// WordPress. --precise takes every row through PHP, so a serialised value keeps
// its lengths whatever is in it.
func wordPressCopyPassArgs(domain string, p wordPressCopyPass) []string {
	return []string{wordPressCopyHost(domain), "search-replace", p.from, p.to, "--all-tables-with-prefix", "--precise", "--format=count", "--skip-plugins", "--skip-themes"}
}

// readWordPressCopyCount reads the number a pass prints last.
func readWordPressCopyCount(stdout []byte) (uint64, bool) {
	lines := bytes.Split(bytes.TrimSpace(stdout), []byte("\n"))
	n, err := strconv.ParseUint(string(bytes.TrimSpace(lines[len(lines)-1])), 10, 48)
	return n, err == nil
}

// isCopy reports whether the finished copy is one: its own database and
// address, no search engines, no timed jobs and no mail.
func (f wordPressCopyFound) isCopy(db, domain string) bool {
	return f.DBName == db && f.Public == "0" && !f.Timed && !f.Mail && len(f.Addresses) > 0 &&
		!slices.ContainsFunc(f.Addresses, func(a string) bool {
			u, err := url.Parse(a)
			return err != nil || !strings.EqualFold(u.Host, domain)
		})
}

func validWordPressCopy(in WordPressCopyInput, id string) bool {
	return in.ExpectedRevision != 0 && in.SourceRevision != 0 && idPattern.MatchString(in.Source) && in.Source != id && validText(in.Reason, 500) && validSecret(in.DBPassword) &&
		validDatabaseName(in.DBName) && wpDBNamePattern.MatchString(in.DBUser) && len(in.DBUser) <= 47
}

// ownsCopyDatabase: the database and its user are the copy's account's, as
// accountDatabases decides for the source's: they carry its username, and not
// that of another account whose username begins with it and "_". names are
// the usernames of every account.
func ownsCopyDatabase(in WordPressCopyInput, username string, names []string) bool {
	_, db := accountDatabases([]string{in.DBName}, username, names)
	_, user := accountDatabases([]string{in.DBUser}, username, names)
	return db && user
}

// wordPressCopyRoom is what must be free in the homes, in MariaDB's folder, in
// the staging folder and in the broker's own state.
type wordPressCopyRoom struct{ homes, databases, stage, state uint64 }

// total is what the disk must have free at most: when all of them are on one.
func (n wordPressCopyRoom) total() uint64 { return n.homes + n.databases + n.stage + n.state }

// wordPressCopyNeed is the room of a copy: the files, and the database twice, in
// the copy and as the dump between the two.
func wordPressCopyNeed(files, database uint64) wordPressCopyRoom {
	return wordPressCopyRoom{homes: files, databases: database, stage: database}
}

func validWordPressCopyResult(r WordPressCopyResult) bool {
	return r.Revision != 0 && wpVersionPattern.MatchString(r.Version) && len(r.Replaced) <= 1000 && !slices.ContainsFunc(r.Replaced, func(a WordPressCopyAddress) bool { return !validDomain(a.Name) })
}
