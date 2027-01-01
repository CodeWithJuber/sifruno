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
	"unicode"
	"unicode/utf8"

	"sifruno/internal/sitefiles"
)

// "WordPress admin" in the panel opens a website's wp-admin signed in,
// without a WordPress password. The panel makes the sign-in's secret, keeps
// it out of everything but the link it gives the browser, and sends the
// broker its SHA-256. The broker asks WordPress for its administrators and
// its own address, puts one small PHP file into public_html that takes the
// secret once, and removes that file a few minutes later (README,
// WordPressLogin).

// WordPressLoginInput asks for one sign-in to an account's live WordPress.
// UserID is the administrator to sign in as; 0 is the only one there is. With
// several, 0 makes nothing and answers with the list to choose from.
type WordPressLoginInput struct {
	ExpectedRevision uint64 `json:"expected_revision"`
	SecretSHA256     string `json:"secret_sha256"`
	UserID           int64  `json:"user_id,omitempty"`
}

// WordPressAdministrator is a WordPress user with the administrator role.
type WordPressAdministrator struct {
	ID    int64  `json:"id"`
	Login string `json:"login"`
}

// WordPressLogin is the sign-in that waits: URL is its page on the website,
// without the secret, which goes after a "#". Or, when URL is empty, who to
// choose from: More says there are more administrators than the list holds.
type WordPressLogin struct {
	URL            string                   `json:"url,omitempty"`
	EndsAt         time.Time                `json:"ends_at,omitzero"`
	User           WordPressAdministrator   `json:"user,omitzero"`
	Administrators []WordPressAdministrator `json:"administrators,omitempty"`
	More           bool                     `json:"more,omitempty"`
}

// WordPressLoginError says why no sign-in was made. Detail is what WP-CLI or
// the file helper said (installDetail's form), for people only: the website's
// own code can write into it.
type WordPressLoginError struct {
	Reason string `json:"reason"`
	Detail string `json:"detail"`
}

func (e *WordPressLoginError) Error() string { return "no WordPress sign-in was made: " + e.Reason }

// The reasons of a WordPressLoginError.
const (
	WordPressLoginContainer = "container" // an app in a container answers for the website
	WordPressLoginStart     = "start"     // WordPress stopped with an error, or its answer could not be read
	WordPressLoginSlow      = "slow"      // WordPress was not ready within wordPressLoginTimeout
	WordPressLoginAddress   = "address"   // WordPress's own address is none of this website's
	WordPressLoginNobody    = "nobody"    // WordPress has no administrator
	WordPressLoginUser      = "user"      // the user chosen is not an administrator
	WordPressLoginFile      = "file"      // the file could not be put into public_html (Detail: sitefiles' code)
	WordPressLoginWaiting   = "waiting"   // maxWaitingWordPressLogins of the website are not cleaned up yet
)

var wordPressLoginReasons = []string{WordPressLoginContainer, WordPressLoginStart, WordPressLoginSlow, WordPressLoginAddress, WordPressLoginNobody, WordPressLoginUser, WordPressLoginFile, WordPressLoginWaiting}

// WordPressLoginService is implemented by the client; the broker serves it
// from the store.
type WordPressLoginService interface {
	WordPressLogin(ctx context.Context, id string, in WordPressLoginInput, actor string) (WordPressLogin, error)
}

const (
	// wordPressLoginTimeout bounds the one WP-CLI run.
	wordPressLoginTimeout = 45 * time.Second
	// wordPressLoginLife is how long a link signs in. Its file stays until
	// wordPressLoginKept, used or not: while it is there, a second press of a
	// used link is answered with a page that says what to do.
	wordPressLoginLife = time.Minute
	wordPressLoginKept = 3 * time.Minute
	// maxWaitingWordPressLogins bounds the files one website has at a time.
	maxWaitingWordPressLogins = 20
	// maxWordPressAdministrators bounds the list to choose from.
	maxWordPressAdministrators = 100
	maxWordPressLoginOutput    = 64 << 10
)

// wordPressLoginPage is the PHP file, up to and with its __halt_compiler();
// what one sign-in needs comes after it.
//
//go:embed wordpress_login.php
var wordPressLoginPage []byte

var (
	wordPressLoginSum  = regexp.MustCompile(`^[0-9a-f]{64}$`)
	wordPressLoginPath = regexp.MustCompile(`^/sifruno-login-[0-9a-f]{32}\.php$`)
)

// wordPressLoginName is the file's name for an ID of randomID's: 128 random
// bits, so the website's own user cannot put something there first.
func wordPressLoginName(id string) string { return "sifruno-login-" + id + ".php" }

// wordPressLoginFile is the whole file of one sign-in. It holds no secret.
func wordPressLoginFile(sum string, ends time.Time, user int64) ([]byte, error) {
	waiting, err := json.Marshal(struct {
		SecretSHA256 string `json:"secret_sha256"`
		Ends         int64  `json:"ends"`
		User         int64  `json:"user"`
	}{sum, ends.Unix(), user})
	if err != nil {
		return nil, err
	}
	return slices.Concat(bytes.TrimSpace(wordPressLoginPage), waiting, []byte("\n")), nil
}

// wordPressLoginMark begins the one line of WP-CLI's output that is read.
const wordPressLoginMark = "sifruno-login:"

// wordPressLoginScript runs in the site's WordPress (wp eval) as its own
// user, without its plugins and theme. It prints WordPress's own address for
// wp-admin and its administrators, one more than the list takes. First it
// removes sign-in files that a restored backup may have brought back.
var wordPressLoginScript = `foreach ((array) glob(ABSPATH . 'sifruno-login-*.php') as $file) {
  if (preg_match('~/sifruno-login-[0-9a-f]{32}\.php$~D', $file) && filemtime($file) < time() - 600) { unlink($file); }
}
$people = get_users(array('role' => 'administrator', 'orderby' => 'login', 'number' => ` + strconv.Itoa(maxWordPressAdministrators+1) + `, 'count_total' => false, 'fields' => array('ID', 'user_login')));
echo "\n` + wordPressLoginMark + `", json_encode(array('address' => site_url('', 'admin'), 'administrators' => array_map(function ($user) { return array('id' => (int) $user->ID, 'login' => $user->user_login); }, $people))), "\n";`

// wordPressLoginArgs is that run's arguments after WP-CLI's own. A
// wp-config.php may build WordPress's address from the host name of the
// request, so the run gets the website's own domain as that, before WordPress
// loads. WP-CLI's --url would do it too, but on a multisite it also picks the
// site: the one at that domain, or none, in place of the main one.
func wordPressLoginArgs(domain string) []string {
	return []string{"--exec=$_SERVER['HTTP_HOST'] = $_SERVER['SERVER_NAME'] = '" + domain + "';", "eval", wordPressLoginScript, "--skip-plugins", "--skip-themes"}
}

// wordPressFound is what WordPress said of itself. Its address is not checked
// yet (wordPressLoginSite); the administrators are only those with an ID and
// a name that can be shown.
type wordPressFound struct {
	Address        string
	Administrators []WordPressAdministrator
	More           bool
}

// readWordPressLogin reads that run. The website's own code ran in it, so the
// line it prints is a claim: at worst it names another user or address of the
// same website.
func readWordPressLogin(stdout []byte, code int, stderr []byte) (wordPressFound, error) {
	if code != 0 {
		if bytes.Contains(stderr, []byte("does not seem to be a WordPress")) || bytes.Contains(stderr, []byte("The site you have requested is not installed")) {
			return wordPressFound{}, ErrNotWordPress
		}
		return wordPressFound{}, &WordPressLoginError{Reason: WordPressLoginStart, Detail: wpcliError(stderr)}
	}
	unread := &WordPressLoginError{Reason: WordPressLoginStart, Detail: "WordPress, or something added to it, ended WP-CLI before it answered"}
	at := bytes.LastIndex(stdout, []byte("\n"+wordPressLoginMark))
	if at < 0 {
		return wordPressFound{}, unread
	}
	line, _, _ := bytes.Cut(stdout[at+1+len(wordPressLoginMark):], []byte("\n"))
	var said struct {
		Address        string                   `json:"address"`
		Administrators []WordPressAdministrator `json:"administrators"`
	}
	if json.Unmarshal(line, &said) != nil {
		return wordPressFound{}, unread
	}
	out := wordPressFound{Address: said.Address, More: len(said.Administrators) > maxWordPressAdministrators}
	for _, one := range said.Administrators[:min(len(said.Administrators), maxWordPressAdministrators)] {
		if one.valid() && !slices.ContainsFunc(out.Administrators, func(a WordPressAdministrator) bool { return a.ID == one.ID }) {
			out.Administrators = append(out.Administrators, one)
		}
	}
	return out, nil
}

// wpcliError is what WP-CLI said of an error, from its first "Error:" on: a
// stack trace may follow, and its end says nothing.
func wpcliError(stderr []byte) string {
	if at := bytes.Index(stderr, []byte("Error: ")); at >= 0 {
		stderr = stderr[at:]
	}
	return installDetail(stderr[:min(len(stderr), 512)])
}

// valid: WordPress keeps a user's name in 60 characters.
func (a WordPressAdministrator) valid() bool {
	return a.ID > 0 && a.Login != "" && utf8.ValidString(a.Login) && utf8.RuneCountInString(a.Login) <= 60 &&
		!strings.ContainsFunc(a.Login, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) })
}

// wordPressLoginSite is the scheme and host of WordPress's own address, when
// that is one of the website's own domains with nothing after it: the browser
// takes the secret there, and WordPress's cookies count only there. A name and
// its www. form are one (domainKey): the web server maps both to this website,
// and no other account can have either.
func wordPressLoginSite(address string, domains []string) (string, bool) {
	u, err := url.Parse(address)
	if err != nil || u.Scheme != "http" && u.Scheme != "https" || u.User != nil || u.Path != "" && u.Path != "/" || u.RawQuery != "" || u.Fragment != "" {
		return "", false
	}
	host := strings.ToLower(u.Host)
	return u.Scheme + "://" + host, slices.ContainsFunc(domains, func(d string) bool { return domainKey(d) == domainKey(host) })
}

// siteNames is the live site's domain and its aliases.
func siteNames(r record) ([]string, bool) {
	d, ok := decodeSiteDomains(r.Domains)
	return append([]string{r.Account.Domain}, d.Aliases...), ok
}

func validWordPressLogin(in WordPressLoginInput) bool {
	return in.ExpectedRevision != 0 && wordPressLoginSum.MatchString(in.SecretSHA256) && in.UserID >= 0
}

// validWordPressLoginAnswer is the client's check: a sign-in, or a list.
func validWordPressLoginAnswer(a WordPressLogin) bool {
	if a.URL == "" {
		return len(a.Administrators) > 1 && len(a.Administrators) <= maxWordPressAdministrators && !slices.ContainsFunc(a.Administrators, func(one WordPressAdministrator) bool { return !one.valid() })
	}
	u, err := url.Parse(a.URL)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && validDomain(u.Host) && wordPressLoginPath.MatchString(u.Path) && u.User == nil && u.RawQuery == "" && u.Fragment == "" &&
		a.User.valid() && !a.EndsAt.IsZero() && len(a.Administrators) == 0
}

// wordPressLoginRequest is the file helper's request to put the file there,
// as a new file only and never through a link, or to take it away.
func wordPressLoginRequest(op, id string, size int) sitefiles.Request {
	return sitefiles.Request{Op: op, Path: "public_html/" + wordPressLoginName(id), Size: int64(size)}
}
