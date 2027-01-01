package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"sifruno/internal/gitpreviews"
	"sifruno/internal/hostaccounts"
	"sifruno/internal/sitefiles"
)

// Previews of pull requests, on a website's Git page (internal/gitpreviews).
// Only an admin turns them on or off: a preview is a hosting account of its
// own, which takes room on the server beyond what the website's plan gives.
// Whoever may open the website's Git page sees its previews and the password
// that opens them, since that is the person who wants to look at them.

// WebsiteGitPreviews are the previews of a website's pull requests.
type WebsiteGitPreviews struct {
	Available   bool                `json:"available" doc:"Whether this panel can make previews."`
	Unavailable string              `json:"unavailable,omitempty" doc:"Why it cannot, and what to do."`
	On          bool                `json:"on"`
	Minutes     int                 `json:"minutes" doc:"How often the repository is looked at, in minutes."`
	Days        int                 `json:"days" doc:"A preview is removed after this many days without a new commit."`
	Most        int                 `json:"most" doc:"How many previews one website has at once."`
	User        string              `json:"user,omitempty" doc:"The user name every preview of the website asks for."`
	Password    string              `json:"password,omitempty" doc:"And the password."`
	Checked     string              `json:"checked,omitempty" doc:"When the repository was last looked at (RFC 3339); empty before the first look since the panel started."`
	Problem     *WebsiteGitProblem  `json:"problem,omitempty" doc:"Why the last look at the repository failed."`
	List        []WebsiteGitPreview `json:"list" doc:"The previews, the newest pull request first."`
	Waiting     []WebsiteGitPull    `json:"waiting" doc:"Pull requests without a preview, because there are as many as there may be."`
}

// WebsiteGitPull is a pull request of a branch of the website's repository.
type WebsiteGitPull struct {
	Number int    `json:"number"`
	Branch string `json:"branch"`
}

// WebsiteGitPreview is one preview.
type WebsiteGitPreview struct {
	WebsiteGitPull
	State      string             `json:"state" enum:"making,updating,ready,failed,suspended,removing"`
	URL        string             `json:"url"`
	Secure     bool               `json:"secure" doc:"Whether it has a certificate, so its address starts with https."`
	Commit     string             `json:"commit" doc:"The branch's newest commit."`
	Live       string             `json:"live" doc:"The commit whose files the preview has; empty before the first."`
	Subject    string             `json:"subject" doc:"The first line of that commit's message."`
	Updated    string             `json:"updated,omitempty" doc:"Since when it has them (RFC 3339)."`
	Submodules int                `json:"submodules" doc:"Submodules that are left out."`
	LFS        bool               `json:"lfs" doc:"The repository keeps large files in Git LFS, which is not fetched."`
	Links      int                `json:"links" doc:"Links in the repository that are left out."`
	Problem    *WebsiteGitProblem `json:"problem,omitempty"`
}

// WebsiteGitPreviewsBody turns previews on or off.
type WebsiteGitPreviewsBody struct {
	On bool `json:"on" doc:"Whether each pull request from a branch of the website's own repository gets a preview. Off removes the ones there are."`
}

type websiteGitPreviewsInput struct {
	AccountID string `path:"account_id"`
	Body      WebsiteGitPreviewsBody
}

const (
	gitPreviewsOff       = "This panel cannot make previews, because it could not open its list of them, so nothing was changed. Whoever runs this server finds the reason in the Sifruno service log."
	gitPreviewsNoAddress = "Previews need the server's public IPv4 address for their own addresses, and the panel does not know it. Start the panel with --dns-ip and that address, as the installation guide says, then open this page again."
	gitPreviewsSave      = "The panel could not save this, so nothing was changed. Its disk may be full. Try again; if it happens again, ask whoever runs this server."
	gitPreviewsOfPreview = "This website is a preview of a pull request itself, so it has no previews of its own. Turn previews on for the website it belongs to."
)

// gitPreviewText are the problems that mean something else for a preview than
// for a deploy of the website.
var gitPreviewText = map[string]string{
	gitpreviews.ProblemBusy:      "The server had other work with this website or its preview, so nothing was changed.",
	gitpreviews.ProblemServer:    "The server did not answer or could not finish this. If it goes on, whoever runs this server finds the reason in the log of the Panel helper.",
	gitpreviews.ProblemOldHelper: "The Panel helper on this server is older than the panel and does not know previews. Update Sifruno on the server, so both have the same version.",
	gitpreviews.ProblemRejected:  "The web server refused the preview's settings, or the website's PHP version is not installed any more. Whoever runs this server can check the web server under Settings.",
	gitpreviews.ProblemNotSaved:  "The panel could not write down what to make, so it made nothing. Its disk may be full: ask whoever runs this server.",
	sitefiles.ErrTooLarge:        "The branch is too large for a preview: its files may have 512 MB, and 64 MB when they are packed. Set a folder of the repository in the Git settings to take only that part, or keep large files out of the repository.",
	sitefiles.ErrTooMany:         "The branch holds more files than a preview takes (100,000). Set a folder of the repository in the Git settings to take only that part.",
	sitefiles.ErrGitNoBranch:     "The branch is not in the repository any more. Its preview is removed soon.",
	sitefiles.ErrQuota:           "There is not enough disk space for this. Git keeps its copy of the branch in the website's own disk quota, and each preview has 1 GB. Delete files the website does not need, or ask whoever runs this server to raise its quota.",
	sitefiles.ErrNoSpace:         "The server's disk does not have enough free space for a preview. Ask whoever runs this server to free space.",
	sitefiles.ErrNotArchive:      "The branch has no files to show in the repository folder of the Git settings.",
	sitefiles.ErrChanged:         "The branch changed while its preview was made.",
	sitefiles.ErrUnsafe:          "The branch has a file whose name cannot be used here. Rename it in the repository.",
	sitefiles.ErrFailed:          "The preview was not finished, for a reason the server did not name.",
}

var notADeploy = strings.NewReplacer(", so nothing was deployed", "", " and nothing was deployed", "", " or deployed", "", ", then deploy again", "")

func webGitPreviewProblem(p *gitpreviews.Problem) *WebsiteGitProblem {
	if p == nil {
		return nil
	}
	text, known := gitPreviewText[p.Code]
	technical := p.Detail
	if !known {
		text, technical = gitRefusal(&hostaccounts.FileError{Code: p.Code, Detail: p.Detail})
		// The rest of a deploy's sentence is as true for a preview, which the
		// panel makes and tries again by itself.
		text = notADeploy.Replace(text)
	}
	return &WebsiteGitProblem{Detail: text, Technical: technical, Since: p.Since.UTC().Format(time.RFC3339)}
}

func previewState(p gitpreviews.Preview) string {
	switch {
	case p.Removing != "":
		return "removing"
	case p.Suspended:
		return "suspended"
	case p.Live == p.Commit:
		return "ready"
	case p.Problem != nil:
		return "failed"
	case p.Updated.IsZero():
		return "making"
	}
	return "updating"
}

func webGitPreviews(o Options, id string, connected bool) WebsiteGitPreviews {
	out := WebsiteGitPreviews{Minutes: int(gitpreviews.Interval / time.Minute), Days: int(gitpreviews.MaxAge / (24 * time.Hour)), Most: gitpreviews.MaxPerSite,
		List: []WebsiteGitPreview{}, Waiting: []WebsiteGitPull{}}
	switch {
	case o.GitPreviews == nil:
		out.Unavailable = gitPreviewsOff
		return out
	case !o.GitPreviews.HasAddress():
		out.Unavailable = gitPreviewsNoAddress
	default:
		out.Available = true
	}
	v := o.GitPreviews.Get(id)
	out.On = v.On && connected
	if out.On {
		out.User, out.Password, out.Problem = v.User, v.Password, webGitPreviewProblem(v.Problem)
		if !v.Checked.IsZero() {
			out.Checked = v.Checked.UTC().Format(time.RFC3339)
		}
	}
	for _, p := range v.Previews {
		scheme := "http"
		if p.Secure {
			scheme = "https"
		}
		row := WebsiteGitPreview{WebsiteGitPull: WebsiteGitPull{Number: p.Number, Branch: p.Branch}, State: previewState(p), URL: fmt.Sprintf("%s://%s/", scheme, p.Domain),
			Secure: p.Secure, Commit: p.Commit, Live: p.Live, Subject: p.Subject, Submodules: p.Submodules, LFS: p.LFS, Links: p.Links, Problem: webGitPreviewProblem(p.Problem)}
		if !p.Updated.IsZero() {
			row.Updated = p.Updated.UTC().Format(time.RFC3339)
		}
		out.List = append(out.List, row)
	}
	for _, p := range v.Waiting {
		out.Waiting = append(out.Waiting, WebsiteGitPull{Number: p.Number, Branch: p.Branch})
	}
	return out
}

// lookAtPreviews has a website's previews follow what was just done to it.
// The looks every few minutes find the same, so nothing depends on it.
func lookAtPreviews(o Options, accountID string) {
	if o.GitPreviews != nil {
		o.GitPreviews.Look(accountID)
	}
}

func setWebsiteGitPreviews(ctx context.Context, o Options, files hostaccounts.FilesService, account hostaccounts.Account, on bool) (*websiteGitOutput, error) {
	if o.GitPreviews == nil {
		return nil, huma.Error503ServiceUnavailable(gitPreviewsOff)
	}
	ctx, cancel := context.WithTimeout(ctx, filesWait)
	defer cancel()
	s, err := files.GitStatus(ctx, account.ID, siteActor(ctx))
	if err == nil && !s.Connected {
		err = &hostaccounts.FileError{Code: sitefiles.ErrGitNotConnected}
	}
	if err != nil {
		return nil, gitSettingsError(err, true)
	}
	if on {
		noteActivityVariant(ctx, "on")
		err = o.GitPreviews.TurnOn(account.ID, account.Domain)
	} else {
		noteActivityVariant(ctx, "off")
		err = o.GitPreviews.TurnOff(account.ID)
	}
	switch {
	case errors.Is(err, gitpreviews.ErrNoAddress):
		return nil, huma.NewError(http.StatusServiceUnavailable, gitPreviewsNoAddress)
	case errors.Is(err, gitpreviews.ErrPreview):
		return nil, huma.Error409Conflict(gitPreviewsOfPreview)
	case err != nil:
		return nil, huma.Error500InternalServerError(gitPreviewsSave, err)
	}
	return &websiteGitOutput{Body: webGit(o, account.ID, s)}, nil
}
