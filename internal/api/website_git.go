package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"sifruno/internal/activitylog"
	"sifruno/internal/gitauto"
	"sifruno/internal/hostaccounts"
	"sifruno/internal/sitefiles"
)

// Deploy from Git, on a website's Files page: the website takes its files
// from one branch of a Git repository. The work is the file helper's
// (internal/sitefiles/git.go), as the website's own user in its home; the
// panel checks the form and explains the answer. It keeps only which websites
// deploy new commits by themselves (internal/gitauto), and the previews of
// pull requests (internal/gitpreviews, website_git_previews.go). The routes
// sit under /api/v1/websites/, so the wizard's admission applies. An API
// token uses none of them (tokenRefusedSiteGit): a deploy puts code on
// a website, which a billing system never needs.

// WebsiteGit is a website's Git settings and its last deploy.
type WebsiteGit struct {
	Connected bool              `json:"connected" doc:"Whether a repository is set. The rest is empty when none is."`
	Source    WebsiteGitSource  `json:"source"`
	PublicKey string            `json:"public_key" doc:"The website's own SSH public key, to be added to a private repository as a read-only deploy key. Its private half stays in the website's home folder."`
	HostKey   string            `json:"host_key" doc:"The fingerprint of the Git server's SSH key, once it is known; empty for https and before the first deploy from a server this version does not know."`
	Last      *WebsiteGitDeploy `json:"last,omitempty" doc:"The last deploy that finished."`
	Automatic WebsiteGitAuto    `json:"automatic"`
	// Previews are in website_git_previews.go.
	Previews WebsiteGitPreviews `json:"previews"`
}

// WebsiteGitAuto says whether new commits are deployed without anyone
// pressing the button, and what became of the last look at the branch.
type WebsiteGitAuto struct {
	Available bool               `json:"available" doc:"Whether this panel can do it."`
	On        bool               `json:"on"`
	Minutes   int                `json:"minutes" doc:"How many minutes pass between two looks at the branch; more after a failure, up to an hour."`
	Checked   string             `json:"checked" doc:"When the branch was last looked at, RFC 3339 in UTC; empty before the first time since the panel started."`
	Waiting   *WebsiteGitWaiting `json:"waiting,omitempty" doc:"A new commit that was not put in place because files are in the way. Deploying by hand asks about them."`
	Problem   *WebsiteGitProblem `json:"problem,omitempty" doc:"Why the last look failed."`
}

// WebsiteGitWaiting is a commit that waits for a deploy by hand.
type WebsiteGitWaiting struct {
	Commit string `json:"commit"`
	Taken  int    `json:"taken" doc:"Files in the way that did not come from Git."`
	Edited int    `json:"edited" doc:"Files that came from Git and were changed on the website since."`
	Since  string `json:"since"`
}

// WebsiteGitProblem is a failed look, in the words a deploy by hand gives.
type WebsiteGitProblem struct {
	Detail    string `json:"detail"`
	Technical string `json:"technical" doc:"What Git said; empty when it said nothing."`
	Since     string `json:"since"`
}

// WebsiteGitSource is where the files come from and where they go.
type WebsiteGitSource struct {
	URL    string `json:"url" maxLength:"500" doc:"The repository: https://host/path for one that anyone can read, git@host:path or ssh://user@host/path for a private one. Never with a password or token in it."`
	Branch string `json:"branch" maxLength:"200" doc:"The branch to deploy, such as main."`
	Folder string `json:"folder" maxLength:"1024" doc:"The folder of the repository to deploy; empty for all of it."`
	Into   string `json:"into" maxLength:"1024" doc:"The website's folder the files go in, relative to the home, such as public_html."`
}

// WebsiteGitDeploy is the last deploy that finished.
type WebsiteGitDeploy struct {
	Commit    string           `json:"commit"`
	Subject   string           `json:"subject" doc:"The first line of the commit's message."`
	Author    string           `json:"author"`
	Committed string           `json:"committed" doc:"When the commit was made, RFC 3339 in UTC."`
	Deployed  string           `json:"deployed" doc:"When its files were put in place, RFC 3339 in UTC."`
	Files     int              `json:"files" doc:"How many files of the repository are in place."`
	Source    WebsiteGitSource `json:"source" doc:"The settings of that deploy, which can have been changed since."`
}

// WebsiteGitRun says what a deploy did.
type WebsiteGitRun struct {
	Placed      bool     `json:"placed" doc:"Whether the files were put in place. When false nothing was changed: files are in the way, and the request did not answer the question about them."`
	Added       int      `json:"added" doc:"Files that were not there."`
	Changed     int      `json:"changed" doc:"Files that changed in the repository since the last deploy."`
	Removed     int      `json:"removed" doc:"Files that left the repository since the last deploy and were removed from the website."`
	Restored    int      `json:"restored" doc:"Files of the last deploy that were gone from the website and were put back."`
	Taken       int      `json:"taken" doc:"Files in the way that did not come from Git. When placed is true they were replaced."`
	TakenNames  []string `json:"taken_names" doc:"The first of them, at most 10."`
	Edited      int      `json:"edited" doc:"Files that came from Git and were changed on the website since. When placed is true they were replaced, or removed when the repository has them no more."`
	EditedNames []string `json:"edited_names" doc:"The first of them, at most 10."`
	Question    string   `json:"question,omitempty" doc:"When placed is false: send it back as replace to replace the files that are in the way."`
	Submodules  int      `json:"submodules" doc:"Submodules (other repositories inside this one), which are left out."`
	LFS         bool     `json:"lfs" doc:"The repository keeps large files in Git LFS, which is not fetched: they arrive as short pointer files."`
}

// WebsiteGitDeployed is a deploy's answer.
type WebsiteGitDeployed struct {
	Git WebsiteGit    `json:"git"`
	Run WebsiteGitRun `json:"run"`
}

// WebsiteGitDeployBody starts a deploy.
type WebsiteGitDeployBody struct {
	Replace string `json:"replace" doc:"Empty, or the question of a deploy that stopped: the files it counted are then replaced. When others are in the way by now, or the branch has another commit, the deploy stops with a new question."`
}

// WebsiteGitAutoBody turns automatic deploys on or off.
type WebsiteGitAutoBody struct {
	On bool `json:"on" doc:"Whether new commits of the branch are deployed by themselves. Such a deploy never replaces a file that is in the way."`
}

type websiteGitOutput struct{ Body WebsiteGit }
type websiteGitDeployedOutput struct{ Body WebsiteGitDeployed }
type websiteGitConnectInput struct {
	AccountID string `path:"account_id"`
	Body      WebsiteGitSource
}
type websiteGitDeployInput struct {
	AccountID string `path:"account_id"`
	Body      WebsiteGitDeployBody
}
type websiteGitAutoInput struct {
	AccountID string `path:"account_id"`
	Body      WebsiteGitAutoBody
}
type websiteGitDisconnectInput struct {
	AccountID string `path:"account_id"`
	Body      struct{}
}

// What the Git routes say. Each says what happened, why, and what to do.
const (
	gitSuspended = "This website is suspended, so its Git settings can be looked at but nothing is changed or deployed. Whoever runs this server can resume it."
	gitBadURL    = "That address cannot be used, so nothing was saved. Give the repository's address as your Git host shows it: https://github.com/owner/repository for one that anyone can read, or git@github.com:owner/repository.git for a private one. A password or token cannot be part of it; a private repository is opened with the key this page shows after you save."
	gitBadBranch = "That branch name cannot be used, so nothing was saved. Give the branch's name as your Git host shows it, such as main."
	gitBadFolder = "That folder of the repository cannot be used, so nothing was saved. Give it as a path inside the repository, such as public or web/site, or leave it empty to deploy the whole repository."
	gitBadInto   = "That website folder cannot be used, so nothing was saved. Give a folder in the website's home, such as public_html or public_html/shop. The home folder itself, .lsns and .sifruno-git cannot be used."
	gitBusy      = "The website is busy: a WordPress install or a restore is writing its files, or four file operations are already running. Nothing was deployed or changed. Wait for them to finish, then try again."
	gitNoAnswer  = "The server did not answer, so the panel cannot tell whether the files were put in place. Reload the page: it shows the last deploy that finished."
	gitAutoOff   = "This panel cannot deploy by itself, because it could not open its list of websites that do, so nothing was changed. Deploy by hand for now. Whoever runs this server finds the reason in the Sifruno service log."
	gitAutoSave  = "The panel could not save this, so nothing was changed. Its disk may be full. Try again; if it happens again, ask whoever runs this server."
	gitBadAnswer = "That does not answer a question of a deploy, so nothing was deployed. Leave replace empty to deploy, and send back the question of the answer to replace the files it names."
	gitHalf      = "The deploy stopped while it was putting files in place, so the website can hold some new files and some old ones. Deploy again to finish it. If it stops again, look under Technical details for the reason: a full disk quota is the usual one."
)

// gitErrorText explains the helper's refusal of a Git operation. Every one
// but git_half changed no file of the website.
var gitErrorText = map[string]struct {
	status int
	detail string
}{
	sitefiles.ErrGitMissing:      {503, "Git is not installed on this server, so nothing was deployed. Ask whoever runs this server to install it: dnf install git-core openssh-clients."},
	sitefiles.ErrGitNotConnected: {409, "No repository is set for this website, so there is nothing to deploy. Reload the page and connect one first."},
	sitefiles.ErrGitBusy:         {409, "The panel is working with this website's repository already, for a deploy or to look for new commits, so nothing was changed. Wait a minute, then reload the page and try again."},
	sitefiles.ErrGitAccess:       {422, "The Git host says there is no such repository, or it is private, so nothing was deployed. Check the address. For a private repository use its SSH address (git@…) and add the key from this page to it as a deploy key."},
	sitefiles.ErrGitKeyRefused:   {422, "The Git host did not accept this website's key, so nothing was deployed. Add the key from this page to the repository as a deploy key (reading is enough), then deploy again."},
	sitefiles.ErrGitNoBranch:     {422, "The repository has no branch with that name, so nothing was deployed. Check the branch's name; it is often main or master."},
	sitefiles.ErrGitNoFolder:     {422, "The branch has no such folder, so nothing was deployed. Check the repository folder in the settings, or leave it empty to deploy the whole repository."},
	sitefiles.ErrGitUnreachable:  {502, "The Git host did not answer, so nothing was deployed. Check the address, then try again in a few minutes. If it keeps failing, this server may not be allowed to connect to that host."},
	sitefiles.ErrGitHostKey:      {502, "The Git host showed another SSH key than the one known for it, so nothing was sent to it or deployed. Its key may have been changed, or something answers in its place. Check the host's announced key fingerprint; if the change is real, disconnect Git here and connect it again. That also makes a new key for this website, which has to be added to the repository in place of the old one."},
	sitefiles.ErrGitPinnedKey:    {502, "The Git host showed another SSH key than the one it publishes, so nothing was sent to it or deployed. Something may answer in its place: ask whoever runs this server to look at its network. If the host has announced a new key, this server needs a newer version of Sifruno; until then, use the repository's https:// address if anyone can read it."},
	sitefiles.ErrGitHostError:    {502, "The Git host answered with an error of its own, or that it gets too many requests, so nothing was deployed. Try again in some minutes, and look at the host's status page if it goes on."},
	sitefiles.ErrGitBadName:      {422, "The repository has a file whose name Git itself refuses to write into a folder, so nothing was deployed. Remove or rename it in the repository, then deploy again."},
	sitefiles.ErrGitInto:         {422, "The website folder of the Git settings is a file, or lies in one, so nothing was deployed. Choose another website folder, or rename that file in the file manager."},
	sitefiles.ErrGitFolder:       {422, "The panel keeps the Git settings in a folder .sifruno-git in the website's home, and there is a link or a file with that name, so nothing was done. Rename or delete it in the file manager, then try again."},
	sitefiles.ErrGitCertificate:  {502, "The Git host's certificate is not one this server trusts, so nothing was deployed. Use the repository's SSH address (git@…) instead, or have the host's certificate put right."},
	sitefiles.ErrGitMemory:       {507, "Git was stopped before it finished, most likely by the website's memory limit, so nothing was deployed. A smaller repository needs less; otherwise ask whoever runs this server to raise the website's memory limit."},
	sitefiles.ErrGitHalf:         {500, gitHalf},
	sitefiles.ErrGitFailed:       {502, "Git could not fetch or read the repository, so nothing was deployed. What Git said is under Technical details."},
	sitefiles.ErrNotFound:        {422, "The website folder is not there, and neither is the folder it would be made in, so nothing was deployed. Make the folder in the file manager, or change the website folder in the Git settings."},
	sitefiles.ErrExists:          {409, "A file or folder appeared at the website folder's name while the deploy ran, so nothing was deployed. Deploy again."},
	sitefiles.ErrIsLink:          {422, "The files would go through a link, and a deploy never writes through links, so nothing was deployed. Delete the link in the file manager, or choose another website folder."},
	sitefiles.ErrNotAFolder:      {422, "The repository has a folder where the website has a file, so nothing was deployed. Rename or delete that file in the file manager, then deploy again."},
	sitefiles.ErrIsAFolder:       {422, "The repository has a file where the website has a folder with files of its own, so nothing was deployed: a deploy never removes such a folder. Rename or delete it in the file manager, then deploy again."},
	sitefiles.ErrPermission:      {403, "The website's own permissions do not allow this, so nothing was deployed: the website's user cannot write in the website folder, or in .sifruno-git. Change the folder's permissions in the file manager, then try again."},
	sitefiles.ErrTooMany:         {413, "The branch holds more than one deploy takes (100,000 files), so nothing was deployed. Set a folder of the repository to deploy only that part."},
	sitefiles.ErrTooLarge:        {413, "The branch's files add up to more than 4 GB, the most one deploy takes, so nothing was deployed. Set a folder of the repository to deploy only that part."},
	sitefiles.ErrTimeLimit:       {504, "Fetching the repository took longer than a deploy may (10 minutes), so it was stopped and nothing was deployed. Try again; if it stops again, the repository is too large or the Git host too slow for this."},
	sitefiles.ErrQuota:           {507, "The website's disk quota is full, so nothing was deployed. Git keeps a copy of the branch beside the website, so a deploy needs about twice the size of its files. Delete files the website does not need, or ask whoever runs this server to raise its quota."},
	sitefiles.ErrNoSpace:         {507, "The server's disk does not have enough free space for these files (some is kept free for the server's other websites), so nothing was deployed. Ask whoever runs this server to free space."},
	sitefiles.ErrLocked:          {409, "The website folder is in .lsns, OpenLiteSpeed's working folder, so nothing was deployed. Choose another website folder, such as public_html."},
	sitefiles.ErrFailed:          {503, "The deploy did not finish, for a reason the server did not name. Look at the website's files, then deploy again."},
}

// gitSettingsText are the refusals that mean something else when the settings
// are read or changed than when their website is deployed.
var gitSettingsText = map[string]struct {
	status int
	detail string
}{
	sitefiles.ErrPermission: {403, "The website's own permissions do not allow this, so the Git settings were not read or changed: the website's user cannot use its home folder, or .sifruno-git in it. Change the folder's permissions in the file manager, then try again."},
	sitefiles.ErrQuota:      {507, "The website's disk quota is full, so the Git settings were not changed. Delete files the website does not need, or ask whoever runs this server to raise its quota."},
	sitefiles.ErrNoSpace:    {507, "The server's disk is full, so the Git settings were not changed. Ask whoever runs this server to free space."},
	sitefiles.ErrFailed:     {503, "The server could not finish this, for a reason it did not name. Reload the page to see the Git settings as they are now, then try again."},
}

// gitSettingsError explains a refusal of a status, a connect or a
// disconnect.
func gitSettingsError(err error, write bool) error {
	var failed *hostaccounts.FileError
	if errors.As(err, &failed) {
		if known, ok := gitSettingsText[failed.Code]; ok {
			return huma.NewError(known.status, known.detail, errors.New("account service: "+err.Error()))
		}
	}
	return websiteGitError(err, write)
}

// gitNamed are the refusals whose detail is a name of the repository: the
// file or folder in the way.
var gitNamed = map[string]string{
	sitefiles.ErrIsLink:     " It is %s.",
	sitefiles.ErrNotAFolder: " It is %s.",
	sitefiles.ErrIsAFolder:  " It is %s.",
	sitefiles.ErrGitBadName: " It is %s.",
}

// gitRefusal is a refusal in words, and what git said when that is not part
// of them.
func gitRefusal(failed *hostaccounts.FileError) (text, said string) {
	known, ok := gitErrorText[failed.Code]
	if !ok {
		known = gitErrorText[sitefiles.ErrFailed]
	}
	if named, ok := gitNamed[failed.Code]; ok && failed.Detail != "" {
		return known.detail + fmt.Sprintf(named, failed.Detail), ""
	}
	return known.detail, failed.Detail
}

func websiteGitError(err error, write bool) error {
	technical := []error{errors.New("account service: " + err.Error())}
	var failed *hostaccounts.FileError
	if errors.As(err, &failed) {
		known, ok := gitErrorText[failed.Code]
		if !ok {
			return websiteFileError(err, write)
		}
		text, said := gitRefusal(failed)
		if said != "" {
			technical = append(technical, errors.New("git: "+said))
		}
		return huma.NewError(known.status, text, technical...)
	}
	switch {
	case errors.Is(err, hostaccounts.ErrConflict):
		return huma.Error409Conflict(gitBusy, technical...)
	case write && errors.Is(err, hostaccounts.ErrUnavailable):
		return huma.Error503ServiceUnavailable(gitNoAnswer, technical...)
	}
	return accountFileError(err, write, technical[0])
}

const gitBase = "/api/v1/websites/sites/{account_id}/git"

var gitPath = regexp.MustCompile(`^/api/v1/websites/sites/[a-f0-9]{32}/git(/(connect|deploy|automatic|previews|disconnect))?$`)

// gitRoutes are the Git POSTs by their last path element, with their
// fields.
var gitRoutes = map[string][]wizardField{
	"connect":    {{name: "url"}, {name: "branch"}, {name: "folder"}, {name: "into"}},
	"deploy":     {{name: "replace"}},
	"automatic":  {{name: "on", flag: true}},
	"previews":   {{name: "on", flag: true}},
	"disconnect": {},
}

// gitRoute names a Git POST: "connect", "deploy", "automatic", "previews",
// "disconnect", or "".
func gitRoute(r *http.Request) string {
	if r.Method != http.MethodPost {
		return ""
	}
	if m := gitPath.FindStringSubmatch(r.URL.Path); m != nil {
		return m[2]
	}
	return ""
}

func allowedGitMutation(r *http.Request) bool { return gitRoute(r) != "" }

func prepareGitJSON(w http.ResponseWriter, r *http.Request) bool {
	return prepareStrictJSON(w, r, gitRoutes[gitRoute(r)])
}

// gitRouteWait is how long a Git request may take to answer, or 0 for any
// other request.
func gitRouteWait(r *http.Request) time.Duration {
	switch {
	case !gitPath.MatchString(r.URL.Path):
		return 0
	case gitRoute(r) == "deploy":
		return transfer
	}
	return filesWait
}

// tokenRefusedSiteGit is true on every Git route of a website.
func tokenRefusedSiteGit(p string) bool {
	rest, ok := strings.CutPrefix(p, "/api/v1/websites/sites/")
	parts := strings.Split(rest, "/")
	return ok && len(parts) >= 2 && parts[1] == "git"
}

func webGitSource(s hostaccounts.GitSource) WebsiteGitSource {
	return WebsiteGitSource{URL: s.URL, Branch: s.Branch, Folder: s.Folder, Into: s.Into}
}

// deployedCommit is the commit whose files are in place for the settings as
// they are now, or "".
func deployedCommit(s hostaccounts.GitStatus) string {
	if d := s.Last; d != nil && (hostaccounts.GitSource{URL: d.URL, Branch: d.Branch, Folder: d.Folder, Into: d.Into}) == s.Source {
		return d.Commit
	}
	return ""
}

func webGitAuto(o Options, id string, connected bool) WebsiteGitAuto {
	out := WebsiteGitAuto{Available: o.GitAuto != nil, Minutes: int(gitauto.Interval / time.Minute)}
	if !out.Available || !connected {
		return out
	}
	site, checked, on := o.GitAuto.Get(id)
	out.On = on
	if !checked.IsZero() {
		out.Checked = checked.UTC().Format(time.RFC3339)
	}
	if w := site.Waiting; w != nil {
		out.Waiting = &WebsiteGitWaiting{Commit: w.Commit, Taken: w.Taken, Edited: w.Edited, Since: w.Since.UTC().Format(time.RFC3339)}
	}
	if p := site.Problem; p != nil {
		detail, technical := gitRefusal(&hostaccounts.FileError{Code: p.Code, Detail: p.Detail})
		out.Problem = &WebsiteGitProblem{Detail: detail, Technical: technical, Since: p.Since.UTC().Format(time.RFC3339)}
	}
	return out
}

// RecordAutomaticDeploy records in Activity what an automatic deploy did,
// as the button's deploy with its own actor.
func RecordAutomaticDeploy(store *activitylog.Store) func(id, domain string, placed bool) {
	return func(id, domain string, placed bool) {
		e := activitylog.Entry{At: time.Now(), Actor: gitauto.Actor, Operation: "deploy-website-git", Method: http.MethodPost, Route: gitBase + "/deploy",
			IDs: map[string]string{"account_id": id, "domain": domain}, Status: http.StatusOK}
		if !placed {
			e.Variant = "stopped"
		}
		store.Record(e)
	}
}

func webGit(ctx context.Context, o Options, id string, s hostaccounts.GitStatus) WebsiteGit {
	out := WebsiteGit{Connected: s.Connected, Source: webGitSource(s.Source), PublicKey: s.PublicKey, HostKey: s.HostKey, Automatic: webGitAuto(o, id, s.Connected), Previews: webGitPreviews(o, id, s.Connected)}
	out.Previews.Unknown = unknownPreviews(ctx, o)
	if d := s.Last; d != nil {
		out.Last = &WebsiteGitDeploy{
			Commit: d.Commit, Subject: d.Subject, Author: d.Author, Committed: d.Committed, Deployed: d.Deployed, Files: d.Files,
			Source: WebsiteGitSource{URL: d.URL, Branch: d.Branch, Folder: d.Folder, Into: d.Into},
		}
	}
	return out
}

// checkGitSource says which field of the form is wrong; nil when the helper
// will admit it.
func checkGitSource(b WebsiteGitSource) (hostaccounts.GitSource, error) {
	// Git takes the transport's name in small letters only.
	if transport, rest, ok := strings.Cut(b.URL, "://"); ok {
		b.URL = strings.ToLower(transport) + "://" + rest
	}
	source := hostaccounts.GitSource{URL: b.URL, Branch: b.Branch, Folder: b.Folder, Into: b.Into}
	if _, _, _, ok := sitefiles.GitAddress(b.URL); !ok {
		return source, huma.Error422UnprocessableEntity(gitBadURL)
	}
	if !sitefiles.GitBranch(b.Branch) {
		return source, huma.Error422UnprocessableEntity(gitBadBranch)
	}
	if !sitefiles.GitInto(b.Into) {
		return source, huma.Error422UnprocessableEntity(gitBadInto)
	}
	if !sitefiles.ValidGitSource(source) {
		return source, huma.Error422UnprocessableEntity(gitBadFolder)
	}
	return source, nil
}

func registerWebsiteGit(a huma.API, o Options) {
	change := func(id, action string) huma.Operation {
		return huma.Operation{OperationID: id, Method: http.MethodPost, Path: gitBase + "/" + action, MaxBodyBytes: 4096, BodyReadTimeout: 5 * time.Second, SkipValidateBody: true, SkipValidateParams: true}
	}
	find := func(ctx context.Context, id string) (hostaccounts.FilesService, hostaccounts.Account, error) {
		files, account, err := filesFor(ctx, o, id, false)
		if err == nil && account.State == "suspended" {
			return nil, account, huma.Error409Conflict(gitSuspended)
		}
		return files, account, err
	}
	huma.Register(a, huma.Operation{OperationID: "get-website-git", Method: http.MethodGet, Path: gitBase, SkipValidateParams: true}, func(ctx context.Context, in *websiteInput) (*websiteGitOutput, error) {
		files, account, err := filesFor(ctx, o, in.AccountID, false)
		if err != nil {
			return nil, err
		}
		s, err := files.GitStatus(ctx, account.ID, siteActor(ctx))
		if err != nil {
			return nil, gitSettingsError(err, false)
		}
		return &websiteGitOutput{Body: webGit(ctx, o, account.ID, s)}, nil
	})
	huma.Register(a, change("connect-website-git", "connect"), func(ctx context.Context, in *websiteGitConnectInput) (*websiteGitOutput, error) {
		source, err := checkGitSource(in.Body)
		if err != nil {
			return nil, err
		}
		files, account, err := find(ctx, in.AccountID)
		if err != nil {
			return nil, err
		}
		ctx, cancel := context.WithTimeout(ctx, filesWait)
		defer cancel()
		s, err := files.ConnectGit(ctx, account.ID, source, siteActor(ctx))
		if err != nil {
			return nil, gitSettingsError(err, true)
		}
		if o.GitAuto != nil {
			o.GitAuto.Changed(account.ID, deployedCommit(s))
		}
		lookAtPreviews(o, account.ID)
		return &websiteGitOutput{Body: webGit(ctx, o, account.ID, s)}, nil
	})
	huma.Register(a, change("deploy-website-git", "deploy"), func(ctx context.Context, in *websiteGitDeployInput) (*websiteGitDeployedOutput, error) {
		files, account, err := find(ctx, in.AccountID)
		if err != nil {
			return nil, err
		}
		if in.Body.Replace != "" && !sitefiles.GitQuestion(in.Body.Replace) {
			return nil, huma.Error422UnprocessableEntity(gitBadAnswer)
		}
		wait, cancel := context.WithTimeout(ctx, transfer)
		defer cancel()
		s, err := files.DeployGit(wait, account.ID, hostaccounts.GitDeployInput{Replace: in.Body.Replace}, siteActor(ctx))
		if err != nil {
			return nil, websiteGitError(err, true)
		}
		r := s.Run
		if !r.Placed {
			noteActivityVariant(ctx, "stopped")
		}
		if o.GitAuto != nil {
			o.GitAuto.Deployed(account.ID, *r)
		}
		return &websiteGitDeployedOutput{Body: WebsiteGitDeployed{Git: webGit(ctx, o, account.ID, s), Run: WebsiteGitRun{
			Placed: r.Placed, Added: r.Added, Changed: r.Changed, Removed: r.Removed, Restored: r.Restored, Question: r.Question,
			Taken: r.Taken, TakenNames: namesOrNone(r.TakenNames), Edited: r.Edited, EditedNames: namesOrNone(r.EditedNames),
			Submodules: r.Submodules, LFS: r.LFS,
		}}}, nil
	})
	huma.Register(a, change("set-website-git-automatic", "automatic"), func(ctx context.Context, in *websiteGitAutoInput) (*websiteGitOutput, error) {
		files, account, err := find(ctx, in.AccountID)
		if err != nil {
			return nil, err
		}
		if o.GitAuto == nil {
			return nil, huma.Error503ServiceUnavailable(gitAutoOff)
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
		if in.Body.On {
			noteActivityVariant(ctx, "on")
			err = o.GitAuto.TurnOn(account.ID, account.Domain, deployedCommit(s))
		} else {
			noteActivityVariant(ctx, "off")
			err = o.GitAuto.TurnOff(account.ID)
		}
		if err != nil {
			return nil, huma.Error500InternalServerError(gitAutoSave, err)
		}
		return &websiteGitOutput{Body: webGit(ctx, o, account.ID, s)}, nil
	})
	huma.Register(a, change("set-website-git-previews", "previews"), func(ctx context.Context, in *websiteGitPreviewsInput) (*websiteGitOutput, error) {
		files, account, err := find(ctx, in.AccountID)
		if err != nil {
			return nil, err
		}
		return setWebsiteGitPreviews(ctx, o, files, account, in.Body.On)
	})
	huma.Register(a, change("disconnect-website-git", "disconnect"), func(ctx context.Context, in *websiteGitDisconnectInput) (*websiteGitOutput, error) {
		files, account, err := find(ctx, in.AccountID)
		if err != nil {
			return nil, err
		}
		ctx, cancel := context.WithTimeout(ctx, filesWait)
		defer cancel()
		s, err := files.DisconnectGit(ctx, account.ID, siteActor(ctx))
		if err != nil {
			return nil, gitSettingsError(err, true)
		}
		if o.GitAuto != nil {
			// One that stays on the list by a disk error is taken off by its
			// next look, which finds no settings.
			_ = o.GitAuto.TurnOff(account.ID)
		}
		lookAtPreviews(o, account.ID)
		return &websiteGitOutput{Body: webGit(ctx, o, account.ID, s)}, nil
	})
}

func namesOrNone(names []string) []string {
	if names == nil {
		return []string{}
	}
	return names
}
