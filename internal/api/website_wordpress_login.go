package api

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"sifruno/internal/hostaccounts"
)

// "WordPress admin" on a website's page: one press opens its wp-admin signed
// in as one of its WordPress administrators, without a WordPress password.
//
// This route makes the sign-in's secret and keeps it nowhere: the browser
// gets it in the part of the link after "#", which it sends to no server, and
// the root broker gets its SHA-256. The broker puts a page into the website
// that takes the secret once, within a minute (hostaccounts.WordPressLogin).
// The panel's own session has no part in it: the link leads to the website's
// own domain.

type websiteWordPressLoginBody struct {
	UserID int64 `json:"user_id,omitempty" doc:"The WordPress administrator to sign in as, from administrators of an earlier answer. Left out: the only one there is."`
}
type websiteWordPressLoginInput struct {
	AccountID string `path:"account_id"`
	Body      websiteWordPressLoginBody
}

// WebsiteWordPressLogin is either the link, or who to choose from.
type WebsiteWordPressLogin struct {
	URL                string                                `json:"url,omitempty" doc:"The address to open in a new browser tab, on the website's own domain. It signs in to wp-admin once and works for a minute. Missing when administrators is there."`
	Login              string                                `json:"login,omitempty" doc:"The WordPress username the link signs in as."`
	LinkExpiresAt      *time.Time                            `json:"link_expires_at,omitempty"`
	Administrators     []hostaccounts.WordPressAdministrator `json:"administrators,omitempty" doc:"WordPress has several administrators and the request named none: nothing was made. Ask again with the user_id of one."`
	MoreAdministrators bool                                  `json:"more_administrators,omitempty" doc:"There are more administrators than the list holds (100)."`
}
type websiteWordPressLoginOutput struct{ Body WebsiteWordPressLogin }

const (
	wordPressLoginNotSetUp  = "This server cannot open WordPress admin from the panel yet, so nobody was signed in. Whoever runs this server can add it by updating Sifruno."
	wordPressLoginNotWP     = "The panel found no WordPress in this website's public_html folder, so nobody was signed in. If WordPress is in a folder of its own, open its wp-admin address and sign in with your WordPress password."
	wordPressLoginNotLive   = "This website is suspended or not set up yet, so its WordPress admin cannot be opened. Whoever runs this server can resume it."
	wordPressLoginBusy      = "Another change is running for this website, such as an update, an install or a restore, so nobody was signed in. Wait a minute, then press WordPress admin again."
	wordPressLoginContainer = "An app in a container answers for this website, not WordPress, so there is no WordPress admin to open."
	wordPressLoginStart     = "WordPress stopped with an error, so nobody was signed in. Open this website's Logs and look at the newest errors, or put back a backup from before it broke. The technical details show what WordPress said."
	wordPressLoginSlow      = "WordPress did not answer in time, so nobody was signed in. Try again in a few minutes. If it stays slow, look at this website's Logs and how much of the server it uses."
	wordPressLoginAddress   = "WordPress uses an address that is not one of this website's domains, so nobody was signed in there. Add that domain to this website under Domains, or correct the WordPress Address in WordPress under Settings, General. The technical details show the address."
	wordPressLoginNobody    = "This WordPress has no administrator, so there is nobody to sign in as. Put back a backup from before the last administrator was removed."
	wordPressLoginUser      = "The person you chose is not an administrator of this WordPress any more, so nobody was signed in. Press WordPress admin again and choose from the new list."
	wordPressLoginBadUser   = "user_id must be the id of an administrator from the list, or left out. Nobody was signed in."
	wordPressLoginFile      = "The panel could not put its one-time sign-in page into this website's public_html folder, so nobody was signed in. Check that public_html is a normal folder the website can write in, then try again."
	wordPressLoginFull      = "This website has no disk space left, so the panel could not put its one-time sign-in page there and nobody was signed in. Delete what is not needed or get more space, then try again."
	wordPressLoginWaiting   = "Too many sign-in links were made for this website in the last few minutes, so no other was made. Wait 3 minutes, then press WordPress admin again."
	wordPressLoginNoAnswer  = "The server did not answer, so nobody was signed in. Try again in a minute."
	wordPressLoginEnded     = "Your panel login was changed or lost this website meanwhile, so WordPress admin was not opened. Reload the page."

	// The broker's own limits are 45 seconds for WordPress and 2 minutes for
	// one file; the page waits a little longer.
	wordPressLoginWait = 3 * time.Minute
)

var (
	wordPressLoginNotSetUpNote = errors.New("account service: no WordPress sign-in; update Sifruno, then restart the Panel helper (sifruno-broker)")

	wordPressLoginPath = regexp.MustCompile(`^/api/v1/websites/sites/[a-f0-9]{32}/wordpress-login$`)
	wordPressLoginPage = regexp.MustCompile(`^/sifruno-login-[a-f0-9]{32}\.php$`)
	wordPressLoginKeys = []wizardField{{name: "user_id", whole: true, optional: true}}
)

func allowedWordPressLoginMutation(r *http.Request) bool {
	return r.Method == http.MethodPost && wordPressLoginPath.MatchString(r.URL.Path)
}

func prepareWordPressLoginJSON(w http.ResponseWriter, r *http.Request) bool {
	return prepareStrictJSON(w, r, wordPressLoginKeys)
}

// tokenRefusedWordPressLogin: a sign-in is for a person in front of a
// browser, never for an API token.
func tokenRefusedWordPressLogin(p string) bool { return wordPressLoginPath.MatchString(p) }

func registerWebsiteWordPressLogin(a huma.API, o Options) {
	huma.Register(a, huma.Operation{OperationID: "open-website-wordpress", Method: http.MethodPost, Path: "/api/v1/websites/sites/{account_id}/wordpress-login", MaxBodyBytes: 4096, BodyReadTimeout: 5 * time.Second, SkipValidateBody: true, SkipValidateParams: true,
		Summary:     "Open a website's WordPress admin, signed in",
		Description: "Makes a link that signs in to the website's wp-admin once, within a minute, as one of its WordPress administrators. No WordPress password is read, made or changed, and nothing stays in the website. With several administrators and no user_id it answers with the list instead. 409 when the website has no WordPress, is suspended or busy, or WordPress uses an address that is not this website's; 422 when WordPress cannot start.",
	}, func(ctx context.Context, in *websiteWordPressLoginInput) (*websiteWordPressLoginOutput, error) {
		site, account, err := findWebsite(ctx, o, in.AccountID)
		switch {
		case err != nil:
			return nil, err
		case site.State == partlyDeleted:
			return nil, huma.Error409Conflict(websitePartly)
		case account.State == "recovery_required":
			return nil, huma.Error503ServiceUnavailable(websiteRecovery, websiteRecoveryNote)
		case account.State != "active":
			return nil, huma.Error409Conflict(wordPressLoginNotLive, websiteSuspendedNote)
		case in.Body.UserID < 0:
			return nil, huma.Error422UnprocessableEntity(wordPressLoginBadUser)
		}
		service, ok := o.Accounts.(hostaccounts.WordPressLoginService)
		if !ok {
			return nil, huma.Error503ServiceUnavailable(wordPressLoginNotSetUp, wordPressLoginNotSetUpNote)
		}
		principal, admitted := requestPrincipal(ctx)
		if !admitted {
			return nil, huma.Error403Forbidden(wordPressLoginEnded)
		}
		raw := make([]byte, 32)
		rand.Read(raw) // crypto/rand never answers an error
		secret := base64.RawURLEncoding.EncodeToString(raw)
		sum := sha256.Sum256([]byte(secret))
		made, err := service.WordPressLogin(ctx, account.ID, hostaccounts.WordPressLoginInput{ExpectedRevision: account.Revision, SecretSHA256: hex.EncodeToString(sum[:]), UserID: in.Body.UserID}, siteActor(ctx))
		if err != nil {
			return nil, wordPressLoginError(err)
		}
		// A login that was reset, turned off or lost this website after the
		// request was let in gets no link; the page that waits for it in the
		// website ends by itself.
		if o.Operator != nil && !o.Operator.StillReaches(principal, account.ID) {
			return nil, huma.Error403Forbidden(wordPressLoginEnded)
		}
		if made.URL == "" {
			noteActivityVariant(ctx, "choice")
			return &websiteWordPressLoginOutput{Body: WebsiteWordPressLogin{Administrators: made.Administrators, MoreAdministrators: made.More}}, nil
		}
		// The secret goes to this website only, whatever the answer says.
		if !wordPressLoginOnSite(made.URL, site) {
			return nil, huma.Error503ServiceUnavailable(wordPressLoginNoAnswer, errors.New("account service: the sign-in page is not on this website's domains"))
		}
		noteActivityID(ctx, "wordpress_user", made.User.Login)
		noteActivityID(ctx, "wordpress_user_id", strconv.FormatInt(made.User.ID, 10))
		ends := made.EndsAt.UTC()
		return &websiteWordPressLoginOutput{Body: WebsiteWordPressLogin{URL: made.URL + "#" + secret, Login: made.User.Login, LinkExpiresAt: &ends}}, nil
	})
}

// wordPressLoginOnSite: an http or https address of the sign-in page on one
// of the website's own domains, and nothing else in it. A name and its www.
// form are one, as for the web server: no other website can have either
// (hostaccounts.ErrDomainTaken).
func wordPressLoginOnSite(address string, site Website) bool {
	u, err := url.Parse(address)
	own := func(name string) bool {
		return strings.TrimPrefix(strings.ToLower(u.Host), "www.") == strings.TrimPrefix(name, "www.")
	}
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.User == nil && u.RawQuery == "" && u.Fragment == "" && wordPressLoginPage.MatchString(u.Path) &&
		(own(site.Domain) || slices.ContainsFunc(site.Aliases, func(d WebsiteDomain) bool { return own(d.Name) }))
}

func wordPressLoginError(err error) error {
	technical := errors.New("account service: " + err.Error())
	var failed *hostaccounts.WordPressLoginError
	if errors.As(err, &failed) {
		said := errors.New("WordPress: " + failed.Detail)
		switch failed.Reason {
		case hostaccounts.WordPressLoginContainer:
			return huma.Error409Conflict(wordPressLoginContainer)
		case hostaccounts.WordPressLoginStart:
			return huma.Error422UnprocessableEntity(wordPressLoginStart, said)
		case hostaccounts.WordPressLoginSlow:
			return huma.Error504GatewayTimeout(wordPressLoginSlow)
		case hostaccounts.WordPressLoginAddress:
			return huma.Error409Conflict(wordPressLoginAddress, errors.New("WordPress's own address: "+failed.Detail))
		case hostaccounts.WordPressLoginNobody:
			return huma.Error409Conflict(wordPressLoginNobody)
		case hostaccounts.WordPressLoginUser:
			return huma.Error409Conflict(wordPressLoginUser)
		case hostaccounts.WordPressLoginFile:
			message := wordPressLoginFile
			if failed.Detail == "quota" || failed.Detail == "no_space" {
				message = wordPressLoginFull
			}
			return huma.Error409Conflict(message, errors.New("file helper: "+failed.Detail))
		case hostaccounts.WordPressLoginWaiting:
			return huma.Error429TooManyRequests(wordPressLoginWaiting)
		}
	}
	switch {
	case errors.Is(err, hostaccounts.ErrNotWordPress):
		return huma.Error409Conflict(wordPressLoginNotWP)
	case errors.Is(err, hostaccounts.ErrNotFound):
		return huma.Error404NotFound(websiteNotFound, technical)
	case errors.Is(err, hostaccounts.ErrConflict):
		return huma.Error409Conflict(wordPressLoginBusy, technical)
	case errors.Is(err, hostaccounts.ErrBusy):
		return serverBusy(err)
	case errors.Is(err, hostaccounts.ErrRecovery):
		return huma.Error503ServiceUnavailable(websiteRecovery, technical, websiteRecoveryNote)
	default:
		return huma.Error503ServiceUnavailable(wordPressLoginNoAnswer, technical)
	}
}
