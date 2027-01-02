package gitpreviews

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path"
	"strings"
	"time"

	"sifruno/internal/hostaccounts"
	"sifruno/internal/sitefiles"
)

// carried is the archive in the preview's home, for the moment it takes to
// unpack it.
const carried = "preview.zip"

// stuck are the refusals that the same commit gets again.
var stuck = map[string]bool{
	sitefiles.ErrTooLarge: true, sitefiles.ErrTooMany: true, sitefiles.ErrTooDeep: true, sitefiles.ErrNotArchive: true,
	sitefiles.ErrUnsafe: true, sitefiles.ErrGitNoFolder: true, sitefiles.ErrGitBadName: true, sitefiles.ErrGitInto: true,
}

// built is what a preview was made of.
type built struct {
	account hostaccounts.Account
	pack    sitefiles.GitPack
	links   int
}

// errParent: the website is not in a state to make previews for. The next
// look says what that means for them.
var errParent = errors.New("the website is suspended, gone or being repaired")

// errGone: somebody deleted the preview's account. The next look sees it too.
var errGone = errors.New("the preview's account is gone")

// errHeld: somebody suspended the preview. The next look sees it too.
var errHeld = errors.New("the preview is suspended")

// build makes a preview, or brings it to the branch's newest commit.
func (r *Runner) build(ctx context.Context, id string, e *entry, p *preview) {
	done, err := r.place(ctx, id, p)
	if stopped(ctx) {
		return
	}
	if errors.Is(err, errParent) || errors.Is(err, errGone) || errors.Is(err, errHeld) {
		r.mu.Lock()
		defer r.mu.Unlock()
		e.next, p.next = time.Time{}, r.config.Now().Add(Interval)
		return
	}
	r.change(func() {
		now := r.config.Now()
		if err != nil {
			p.Problem = r.trouble(p.Problem, err)
			p.next = now.Add(wait(p.fails))
			if stuck[p.Problem.Code] {
				p.next = now.Add(stuckInterval)
			}
			p.fails++
			return
		}
		if p.Commit != done.pack.Commit {
			// The branch moved on since the last look.
			p.Commit, p.Moved = done.pack.Commit, r.now()
		}
		p.Live, p.Subject, p.Updated = done.pack.Commit, done.pack.Subject, r.now()
		p.Submodules, p.LFS, p.Links = done.pack.Submodules, done.pack.LFS, done.links
		p.Secure = done.account.Certificate.NotAfter != 0
		p.Problem, p.fails, p.next = nil, 0, now.Add(Interval)
	})
}

// place does the work of build. Each step looks at what is there first, so it
// can be stopped at any point and done again. The files come last, after the
// password.
func (r *Runner) place(ctx context.Context, id string, p *preview) (built, error) {
	b := r.config.Broker
	accounts, err := b.List(ctx)
	if err != nil {
		return built{}, err
	}
	parent, there := find(accounts, func(a hostaccounts.Account) bool { return a.ID == id })
	if !there || parent.State != "active" || parent.Web.PHPVersion == "" {
		return built{}, errParent
	}
	a, there := p.account(accounts)
	if !there && p.AccountID != "" {
		return built{}, errGone
	}
	if there && a.State == "suspended" {
		return built{}, errHeld
	}
	if !there {
		reason := fmt.Sprintf("Preview of pull request %d of %s", p.Number, parent.Domain)
		if a, err = b.Create(ctx, hostaccounts.CreateInput{Username: p.Username, Domain: p.Domain, Reason: reason}, Actor); err != nil {
			return built{}, err
		}
	}
	if a.ID == id {
		return built{}, errors.New("a preview cannot be the website itself")
	}
	if p.AccountID == "" {
		r.change(func() { p.AccountID = a.ID })
	}
	if a.Limits != parent.Limits {
		plan := hostaccounts.PlanInput{Plan: "default", Limits: parent.Limits, ExpectedRevision: a.Revision, Reason: "A preview has the limits of its website"}
		changed, err := b.SetPlan(ctx, a.ID, plan, Actor)
		if err != nil {
			return built{}, err
		}
		changed.Web, changed.Certificate = a.Web, a.Certificate
		a = changed
	}
	if web := (hostaccounts.WebState{PHPVersion: parent.Web.PHPVersion, QuotaMiB: QuotaMiB}); a.Web != web {
		res, err := b.SetWeb(ctx, a.ID, hostaccounts.WebInput{PHPVersion: web.PHPVersion, QuotaMiB: web.QuotaMiB, ExpectedRevision: a.Revision, Reason: "A preview has the PHP version of its website"}, Actor)
		if err != nil {
			return built{}, err
		}
		res.Account.Certificate = a.Certificate
		a = res.Account
	}
	if a, err = r.lock(ctx, id, a); err != nil {
		return built{}, err
	}

	status, err := b.PackGit(ctx, id, p.Branch, Actor)
	if err != nil {
		return built{}, err
	}
	if status.Pack == nil {
		return built{}, hostaccounts.ErrUnavailable
	}
	err = r.carry(ctx, id, a.ID, status.Pack.Size)
	// The website needs the archive no longer, also when that failed. One
	// that stays is removed by the next pack.
	_, _ = b.DeleteFile(ctx, id, sitefiles.GitPackFile, Actor)
	if err != nil {
		return built{}, err
	}
	into := status.Source.Into
	// From here on the preview has the files of no commit until all are there.
	r.change(func() { p.Live = "" })
	if err := r.empty(ctx, a.ID, into); err != nil {
		return built{}, err
	}
	out, err := b.ExtractArchive(ctx, a.ID, hostaccounts.FileExtractInput{Path: carried, To: into, Overwrite: true}, Actor)
	if err != nil {
		return built{}, err
	}
	if _, err := b.DeleteFile(ctx, a.ID, carried, Actor); err != nil {
		return built{}, err
	}
	return built{account: a, pack: *status.Pack, links: out.Links}, nil
}

// lock puts the password on the whole preview.
func (r *Runner) lock(ctx context.Context, id string, a hostaccounts.Account) (hostaccounts.Account, error) {
	view, err := r.config.Broker.Protection(ctx, a.ID)
	if err != nil {
		return a, err
	}
	for _, f := range view.Folders {
		if f.Path == hostaccounts.WholeWebsite {
			return a, nil
		}
	}
	r.mu.Lock()
	var password string
	if e := r.sites[id]; e != nil {
		password = e.Password
	}
	r.mu.Unlock()
	changed, err := r.config.Broker.ChangeProtection(ctx, a.ID, hostaccounts.ProtectionInput{Change: hostaccounts.ProtectFolder, Folder: hostaccounts.WholeWebsite,
		User: User, Password: password, ExpectedRevision: view.Revision, Reason: "A preview asks for a password"}, Actor)
	if err != nil {
		return a, err
	}
	changed.Web, changed.Certificate = a.Web, a.Certificate
	return changed, nil
}

// carry takes the archive from the website's home to the preview's.
func (r *Runner) carry(ctx context.Context, from, to string, size int64) error {
	entry, body, err := r.config.Broker.DownloadFile(ctx, from, sitefiles.GitPackFile, Actor)
	if err != nil {
		return err
	}
	defer body.Close()
	if entry.Size != size {
		return &hostaccounts.FileError{Code: sitefiles.ErrChanged}
	}
	_, err = r.config.Broker.UploadFile(ctx, to, hostaccounts.FileUploadInput{Path: carried, Size: size, Overwrite: true}, io.LimitReader(body, size), Actor)
	return err
}

// empty removes what an earlier commit, or a program in the preview, left: a
// preview shows its commit and nothing else. The web root itself stays, and
// so do the folders above into.
func (r *Runner) empty(ctx context.Context, id, into string) error {
	const root = "public_html"
	for {
		list, err := r.config.Broker.ListFiles(ctx, id, root, Actor)
		if err != nil {
			return err
		}
		for _, f := range list.Entries {
			if _, err := r.config.Broker.DeleteFile(ctx, id, path.Join(root, f.Name), Actor); err != nil && !missing(err) {
				return err
			}
		}
		if !list.Truncated || len(list.Entries) == 0 {
			break
		}
	}
	if into != root && !strings.HasPrefix(into, root+"/") {
		if _, err := r.config.Broker.DeleteFile(ctx, id, into, Actor); err != nil && !missing(err) {
			return err
		}
	}
	// The unpacking makes the last folder itself.
	names := strings.Split(into, "/")
	for i := 1; i < len(names); i++ {
		if _, err := r.config.Broker.MakeFolder(ctx, id, strings.Join(names[:i], "/"), Actor); err != nil && !exists(err) {
			return err
		}
	}
	return nil
}

func missing(err error) bool { return refusedWith(err, sitefiles.ErrNotFound) }
func exists(err error) bool  { return refusedWith(err, sitefiles.ErrExists) }

func refusedWith(err error, code string) bool {
	var refused *hostaccounts.FileError
	return errors.As(err, &refused) && refused.Code == code
}

// stopped: the panel stops, so what just ended says nothing about the preview.
func stopped(ctx context.Context) bool { return errors.Is(ctx.Err(), context.Canceled) }

// certify asks for a preview's certificate. Without one the preview opens with
// http, and the next try comes within an hour.
func (r *Runner) certify(ctx context.Context, p *preview) {
	accounts, err := r.config.Broker.List(ctx)
	secure := false
	if a, there := p.account(accounts); err == nil && there && a.State == "active" {
		if secure = a.Certificate.NotAfter != 0; !secure {
			_, _, err = r.config.Certificates.Secure(ctx, a.ID, a.Domain, a.Revision)
			secure = err == nil
		}
	}
	if stopped(ctx) {
		return
	}
	if err != nil {
		r.config.Log("Git previews: no certificate for " + p.Domain + " yet: " + detail(err))
	}
	r.change(func() {
		p.Secure = secure
		p.secure = r.config.Now().Add(maxInterval)
	})
}
