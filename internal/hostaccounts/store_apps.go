package hostaccounts

import (
	"context"
	"errors"
	"time"
)

// installApp installs a listed app into an account's live, empty site, as the
// account's user. It holds the account busy as installWordPress does, and
// like it journals nothing: only the tenant's own files change, with the
// tenant's own rights.
func (s *store) installApp(ctx context.Context, id string, in AppInput, actor string) (AppResult, error) {
	if snapshotReentry(ctx, s) {
		return AppResult{}, ErrConflict
	}
	r, err := s.beginSiteRun(ctx, id, in.ExpectedRevision, actor, func(r record) bool {
		app, ok := AppByID(in.App)
		return ok && validApp(in, r.Account.Username) && validAppPHP(app, r.Web.PHPVersion)
	})
	if err != nil {
		return AppResult{}, err
	}
	defer s.endInstall(id)
	started := time.Now()
	installCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), appTimeout)
	defer cancel()
	result, err := s.native.InstallApp(installCtx, r, in)
	if errors.Is(err, ErrRecovery) {
		logRecovery("app", r, "install", err)
	}
	if err == nil {
		// The apps ship .htaccess files that close their folders.
		s.refreshAfterInstall(r, started, appTimeout)
	}
	return result, err
}
