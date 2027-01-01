package hostaccounts

import "context"

// removeSoftQuotasAtStart takes off the soft disk limit that releases up to
// 0.9.5 set a tenth under every website's disk limit. It was meant as a
// warning margin, but XFS refuses every write of a user who has been above
// it for seven days: a website at 92% of its disk limit, which the panel
// showed as almost full, could then write no file.
//
// It runs before the broker's socket accepts requests. It changes no record
// and no disk limit, so nothing is journaled and every account is done,
// also a suspended one and one with an unfinished operation. A user without
// a soft limit keeps none, so each start after the first changes nothing.
func (s *store) removeSoftQuotasAtStart(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.web == nil {
		return nil
	}
	items, err := s.records()
	if err != nil {
		return err
	}
	var uids []int
	for _, r := range items {
		if r.Web.enabled() || r.WebNext.enabled() {
			uids = append(uids, r.Account.UID)
		}
	}
	if len(uids) == 0 {
		return nil
	}
	return s.native.RemoveSoftQuotas(ctx, uids)
}
