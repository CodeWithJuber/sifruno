package hostaccounts

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"time"

	bolt "go.etcd.io/bbolt"
	"sifruno/internal/sitefiles"
)

// wordPressLoginBucket holds a record for each sign-in file that may be in a
// website's public_html, keyed by the ID in its name. The record is there
// before the file is and goes after it, so a broker that stopped between the
// two still takes the file away.
var wordPressLoginBucket = []byte("hostbroker-wordpress-login-v1")

type wordPressLoginRecord struct {
	AccountID string    `json:"account_id"`
	RemoveAt  time.Time `json:"remove_at"`
}

// wordPressLoginState lets tests set the clock and the next file's ID.
type wordPressLoginState struct {
	now   func() time.Time
	newID func() (string, error)
}

func (s *store) wordPressLoginNow() time.Time {
	if s.wordPressLogins.now != nil {
		return s.wordPressLogins.now().UTC()
	}
	return time.Now().UTC()
}

// wordPressLogin makes one sign-in to an account's live WordPress. It counts
// as a file operation of the account (fileReady): it changes no record of the
// account, and it is refused while the website is suspended or while an
// install, an update or a restore writes into it. It runs to its end when the
// person who asked is gone; the sign-in is then never used.
func (s *store) wordPressLogin(ctx context.Context, id string, in WordPressLoginInput, actor string) (WordPressLogin, error) {
	if ctx == nil || !idPattern.MatchString(id) || !validWordPressLogin(in) || !validText(actor, 120) {
		return WordPressLogin{}, ErrInvalid
	}
	if snapshotReentry(ctx, s) {
		return WordPressLogin{}, ErrConflict
	}
	r, release, err := s.fileReady(ctx, id, true)
	if err != nil {
		return WordPressLogin{}, err
	}
	defer release()
	if r.Account.Revision != in.ExpectedRevision || !r.Web.enabled() {
		return WordPressLogin{}, ErrConflict
	}
	s.mu.Lock()
	app := s.apps[id].serves()
	s.mu.Unlock()
	if app {
		return WordPressLogin{}, &WordPressLoginError{Reason: WordPressLoginContainer}
	}
	domains, ok := siteNames(r)
	if !ok {
		return WordPressLogin{}, ErrUnavailable
	}
	reading, cancel := context.WithTimeout(context.WithoutCancel(ctx), wordPressLoginTimeout)
	defer cancel()
	found, err := s.native.WordPressAdministrators(reading, r)
	if err != nil {
		if reading.Err() != nil {
			return WordPressLogin{}, &WordPressLoginError{Reason: WordPressLoginSlow}
		}
		return WordPressLogin{}, err
	}
	site, ours := wordPressLoginSite(found.Address, domains)
	if !ours {
		return WordPressLogin{}, &WordPressLoginError{Reason: WordPressLoginAddress, Detail: installDetail([]byte(found.Address))}
	}
	if len(found.Administrators) == 0 {
		return WordPressLogin{}, &WordPressLoginError{Reason: WordPressLoginNobody}
	}
	if in.UserID == 0 && len(found.Administrators) > 1 {
		return WordPressLogin{Administrators: found.Administrators, More: found.More}, nil
	}
	user := found.Administrators[0]
	for _, one := range found.Administrators {
		if one.ID == in.UserID {
			user = one
		}
	}
	if in.UserID != 0 && user.ID != in.UserID {
		return WordPressLogin{}, &WordPressLoginError{Reason: WordPressLoginUser}
	}
	ends := s.wordPressLoginNow().Add(wordPressLoginLife).Truncate(time.Second)
	name, err := s.putWordPressLogin(ctx, r, in.SecretSHA256, ends, user.ID)
	if err != nil {
		return WordPressLogin{}, err
	}
	return WordPressLogin{URL: site + "/" + name, EndsAt: ends, User: user}, nil
}

// putWordPressLogin records the file, then puts it into public_html through
// the file helper, and answers with its name.
func (s *store) putWordPressLogin(ctx context.Context, r record, sum string, ends time.Time, user int64) (string, error) {
	newID := randomID
	if s.wordPressLogins.newID != nil {
		newID = s.wordPressLogins.newID
	}
	id, err := newID()
	if err != nil {
		return "", err
	}
	file, err := wordPressLoginFile(sum, ends, user)
	if err != nil {
		return "", ErrUnavailable
	}
	if err := s.recordWordPressLogin(id, wordPressLoginRecord{AccountID: r.Account.ID, RemoveAt: s.wordPressLoginNow().Add(wordPressLoginKept)}); err != nil {
		return "", err
	}
	_, err = s.askHelper(ctx, r, wordPressLoginRequest(sitefiles.OpWrite, id, len(file)), bytes.NewReader(file), nil)
	var refused *FileError
	if errors.As(err, &refused) {
		// On ErrFailed the file may be there, so its record stays. On every
		// other refusal nothing was written: what is at that name is not the
		// broker's, and without a record nothing takes it away.
		if refused.Code != sitefiles.ErrFailed {
			if err := s.dropWordPressLogin(id); err != nil {
				return "", err
			}
		}
		return "", &WordPressLoginError{Reason: WordPressLoginFile, Detail: refused.Code}
	}
	return wordPressLoginName(id), err
}

// recordWordPressLogin adds a record, when the account has room for one.
func (s *store) recordWordPressLogin(id string, rec wordPressLoginRecord) error {
	raw, err := json.Marshal(rec)
	if err != nil {
		return ErrUnavailable
	}
	full := false
	if s.db.Update(func(tx *bolt.Tx) error {
		b, err := tx.CreateBucketIfNotExists(wordPressLoginBucket)
		if err != nil {
			return err
		}
		have := 0
		if err := b.ForEach(func(_, v []byte) error {
			var one wordPressLoginRecord
			if json.Unmarshal(v, &one) == nil && one.AccountID == rec.AccountID {
				have++
			}
			return nil
		}); err != nil {
			return err
		}
		if full = have >= maxWaitingWordPressLogins; full {
			return nil
		}
		return b.Put([]byte(id), raw)
	}) != nil {
		return ErrUnavailable
	}
	if full {
		return &WordPressLoginError{Reason: WordPressLoginWaiting}
	}
	return nil
}

func (s *store) dropWordPressLogin(id string) error {
	if s.db.Update(func(tx *bolt.Tx) error {
		if b := tx.Bucket(wordPressLoginBucket); b != nil {
			return b.Delete([]byte(id))
		}
		return nil
	}) != nil {
		return ErrUnavailable
	}
	return nil
}

// sweepWordPressLogins takes away every sign-in file whose time is over, used
// or not, in a suspended website too. A file that cannot be removed now keeps
// its record for the next sweep.
func (s *store) sweepWordPressLogins(ctx context.Context) error {
	over := map[string]string{}
	now := s.wordPressLoginNow()
	if s.db.View(func(tx *bolt.Tx) error {
		b := tx.Bucket(wordPressLoginBucket)
		if b == nil {
			return nil
		}
		return b.ForEach(func(k, v []byte) error {
			var rec wordPressLoginRecord
			if json.Unmarshal(v, &rec) != nil || !now.Before(rec.RemoveAt) {
				over[string(k)] = rec.AccountID
			}
			return nil
		})
	}) != nil {
		return ErrUnavailable
	}
	var failed error
	for id, account := range over {
		if err := s.removeWordPressLogin(ctx, account, id); err != nil {
			failed = err
		}
	}
	return failed
}

func (s *store) removeWordPressLogin(ctx context.Context, account, id string) error {
	r, release, err := s.fileReady(ctx, account, false)
	if errors.Is(err, ErrNotFound) {
		return s.dropWordPressLogin(id) // the account is deleted, its home with it
	}
	if err != nil {
		return err
	}
	defer release()
	_, err = s.askHelper(ctx, r, wordPressLoginRequest(sitefiles.OpDelete, id, 0), nil, nil)
	var refused *FileError
	if err != nil && (!errors.As(err, &refused) || refused.Code != sitefiles.ErrNotFound && refused.Code != sitefiles.ErrIsLink && refused.Code != sitefiles.ErrNotAFolder) {
		return err
	}
	// Removed; or not there, or no way to it but a link the website's user
	// made, which is not followed.
	return s.dropWordPressLogin(id)
}

// expireWordPressLogins sweeps now and then every interval. It says once that
// a file could not be removed, until one sweep worked again.
func (s *store) expireWordPressLogins(ctx context.Context, interval time.Duration) {
	tick := time.NewTicker(interval)
	defer tick.Stop()
	said := false
	for {
		err := s.sweepWordPressLogins(ctx)
		if err != nil && !said && ctx.Err() == nil {
			fmt.Fprintln(os.Stderr, "sifruno broker: a used or ended WordPress sign-in file could not be removed from its website yet; it signs nobody in, and the broker tries again every minute")
		}
		said = err != nil
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}
