package hostaccounts

import (
	"context"
	"errors"
)

// errWebAccessSkipped: some websites did not get the web server's read
// access at start, each for a reason of its own.
var errWebAccessSkipped = errors.New("some websites were left out")

// grantWebAccessAtStart gives the user OpenLiteSpeed's workers run as now
// (--web-user) read access to every website, before the broker's socket
// accepts requests. A website gets that access when it is made, for the
// user of that day, and the user can change afterwards: OpenLiteSpeed 1.9.6
// added workerUser, a separate account for its workers, and a server whose
// config names one answers 403 for every website that only the old user may
// read. An access that is right already is left alone, so a start without
// such a change writes nothing.
//
// The entry replaces the one of the old user on the home and public_html,
// and on the realm files of protected folders. The ones of the folders a
// person protected on the site's page are made again where they are missing,
// and the ones no set names are removed (protection.go). Files a move from another
// server made readable for that server's web user (grantWebRead) keep their
// entry for the old user: only the account's own files tell which they are.
//
// It changes no record, so nothing is journaled. A suspended website is
// done too, or it would answer 403 once resumed. One whose folders its
// tenant changed, or with an unfinished operation, is left as it is: that
// is no other website's concern, and "Use this folder" or the operation's
// end grants it.
func (s *store) grantWebAccessAtStart(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.web == nil {
		return nil
	}
	items, err := s.records()
	if err != nil {
		return err
	}
	var skipped error
	for _, r := range items {
		if ctx.Err() != nil {
			return ErrUnavailable
		}
		if !r.Web.enabled() || r.Pending != nil || s.native.VerifyIdentity(r) != nil {
			continue
		}
		if s.native.GrantWebAccess(ctx, r) != nil {
			skipped = errWebAccessSkipped
		}
		if s.ownRealmsAtStart(ctx, r) != nil {
			skipped = errWebAccessSkipped
		}
		if r.Folders != "" && s.native.GrantSiteRealms(ctx, siteName(r.Account.ID)) != nil {
			skipped = errWebAccessSkipped
		}
	}
	return skipped
}
