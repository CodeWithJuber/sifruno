package hostaccounts

import (
	"context"
	"errors"
	"time"
)

// installWordPress installs WordPress into an account's live site with
// WP-CLI, as the account's user. The checks run under the broker lock; the
// install does not, so a slow download holds no other account. The account
// is marked busy meanwhile. Nothing is journaled: the install changes only
// the tenant's own files, with the tenant's own rights, and the panel's job
// log records who asked for it.
func (s *store) installWordPress(ctx context.Context, id string, in WordPressInput, actor string) (WordPressResult, error) {
	if snapshotReentry(ctx, s) {
		return WordPressResult{}, ErrConflict
	}
	r, err := s.beginSiteRun(ctx, id, in.ExpectedRevision, actor, func(r record) bool { return validWordPress(in, r.Account.Username) })
	if err != nil {
		return WordPressResult{}, err
	}
	defer s.endInstall(id)
	started := time.Now()
	installCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), wordpressTimeout)
	defer cancel()
	result, err := s.native.InstallWordPress(installCtx, r, in)
	if errors.Is(err, ErrRecovery) {
		logRecovery("wordpress", r, "install", err)
	}
	if err == nil {
		// WordPress's plugins ship .htaccess files that close their
		// folders: the new site has their rules before the install answers.
		s.refreshAfterInstall(r, started, wordpressTimeout)
		// The firewall's WordPress exclusions are on for it from now on, on
		// the web operation's own limit: the install has outlasted the
		// request's (requestTime, http.go), and a change under that limit
		// would be refused before it starts.
		markCtx, markCancel := webContext(ctx)
		s.markFirewallWordPress(markCtx, id)
		markCancel()
	}
	return result, err
}

// beginSiteRun checks, under the broker lock, that a program may run as the
// account's user in its live site (the WordPress install, the placeholder
// page), and marks the account busy until endInstall. valid checks the
// caller's input against the account's record.
func (s *store) beginSiteRun(ctx context.Context, id string, revision uint64, actor string, valid func(record) bool) (record, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !idPattern.MatchString(id) || !validText(actor, 120) {
		return record{}, ErrInvalid
	}
	if s.web == nil {
		return record{}, ErrUnavailable
	}
	items, err := s.mutationReady(ctx)
	if err != nil {
		return record{}, err
	}
	for _, r := range items {
		if r.Account.ID != id {
			continue
		}
		if revision == 0 || !valid(r) {
			return record{}, ErrInvalid
		}
		// The site must be live first: the program is the site's PHP.
		if r.Account.Revision != revision || r.Account.State != "active" || !r.Web.enabled() || s.installing[id] {
			return record{}, ErrConflict
		}
		if s.native.Verify(ctx, r) != nil {
			return record{}, ErrConflict
		}
		if s.installing == nil {
			s.installing = map[string]bool{}
		}
		s.installing[id] = true
		return r, nil
	}
	return record{}, ErrNotFound
}

func (s *store) endInstall(id string) {
	s.mu.Lock()
	delete(s.installing, id)
	s.mu.Unlock()
}

// wordPressUpdates checks an account's live WordPress site for newer
// versions of its core, plugins and themes with WP-CLI, as the account's
// user. Like the install it holds the account busy, so a check never runs
// beside an install or another check, and it changes nothing: WP-CLI only
// refreshes WordPress's own record of the updates wordpress.org offers.
func (s *store) wordPressUpdates(ctx context.Context, id string, in WordPressUpdatesInput, actor string) (WordPressUpdates, error) {
	if snapshotReentry(ctx, s) {
		return WordPressUpdates{}, ErrConflict
	}
	r, err := s.beginSiteRun(ctx, id, in.ExpectedRevision, actor, func(record) bool { return true })
	if err != nil {
		return WordPressUpdates{}, err
	}
	defer s.endInstall(id)
	checkCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), wordpressUpdatesTimeout)
	defer cancel()
	return s.native.WordPressUpdates(checkCtx, r)
}

// updateWordPress updates an account's live WordPress core, plugins or
// themes with WP-CLI, as the account's user. It holds the account busy as
// the install does, so it never runs beside an install, a check or another
// update. Like the install it journals nothing: WP-CLI changes only the
// tenant's own files, with the tenant's own rights, and the panel's job log
// records who asked. The panel takes a backup before it asks.
func (s *store) updateWordPress(ctx context.Context, id string, in UpdateWordPressInput, actor string) (UpdateWordPressResult, error) {
	if snapshotReentry(ctx, s) {
		return UpdateWordPressResult{}, ErrConflict
	}
	r, err := s.beginSiteRun(ctx, id, in.ExpectedRevision, actor, func(record) bool { return validUpdateWordPress(in) })
	if err != nil {
		return UpdateWordPressResult{}, err
	}
	defer s.endInstall(id)
	started := time.Now()
	updateCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), wordpressUpdateTimeout)
	defer cancel()
	result, err := s.native.UpdateWordPress(updateCtx, r, in)
	// New plugin versions ship .htaccess files, as the install's do; a
	// stopped update may have written some. Nothing ran when the site's PHP
	// or WP-CLI was missing, or WordPress is not installed.
	if !errors.Is(err, ErrUnavailable) && !errors.Is(err, ErrNotWordPress) {
		s.refreshAfterInstall(r, started, wordpressUpdateTimeout)
	}
	return result, err
}
