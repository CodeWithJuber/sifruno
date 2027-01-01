package hostaccounts

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"time"

	"golang.org/x/sys/unix"
	"sifruno/internal/mailcopy"
)

// ---- The mailbox's own calls to Stalwart ----------------------------------

const (
	// The copy key's name, which the mailbox's owner can see in Stalwart, and
	// how long it works.
	copyKeyName = "Sifruno mail copy"
	copyKeyLife = 30 * 24 * time.Hour
)

// copyKeyPermissions is all a copy key may do, and only from this server:
// what the program that adds the messages needs, and what the broker itself
// does with the key, which is to take back what a message in Junk taught the
// spam filter and to remove the key. It cannot open a folder, read or delete
// a message, send one, or change the mailbox.
var copyKeyPermissions = append(slices.Clone(mailcopy.CopyRights),
	"sysSpamTrainingSampleQuery", "sysSpamTrainingSampleGet", "sysSpamTrainingSampleDestroy", "sysAppPasswordDestroy")

// postAs sends the calls signed in as the mailbox address, not with the
// broker's API key.
func (p *stalwartJMAP) postAs(ctx context.Context, address, password string, calls ...jmapCall) (int, []byte, error) {
	_, tlsConfig, err := p.credentials()
	if err != nil {
		return 0, nil, err
	}
	return p.post(ctx, tlsConfig, "Basic "+base64.StdEncoding.EncodeToString([]byte(address+":"+password)), calls)
}

// errKeyRefused: the mail server does not let the mailbox sign in with this
// key: it ended or was removed, or the mailbox is gone or stopped.
var errKeyRefused = errors.New("the mail server refuses the key")

// askAs makes one call signed in as the mailbox, and reads its answer into
// out.
func (p *stalwartJMAP) askAs(ctx context.Context, address, password, method string, args, out any) error {
	call := jmapCall{method, args}
	status, raw, err := p.postAs(ctx, address, password, call)
	switch {
	case err != nil:
		return err
	case status == 401 || status == 403:
		return errKeyRefused
	case status != 200:
		return ErrUnavailable
	}
	answers, err := jmapAnswers(raw, []jmapCall{call})
	if err != nil || json.Unmarshal(answers[0], out) != nil {
		return ErrUnavailable
	}
	return nil
}

// SignsIn asks for nothing (Core/echo): the status says it. Stalwart 1.3.2
// and 1.4.0 answer 401 to a wrong password, and 403 to the right one of a
// mailbox that may not sign in.
func (p *stalwartJMAP) SignsIn(ctx context.Context, address, password string) (bool, error) {
	status, _, err := p.postAs(ctx, address, password, jmapCall{"Core/echo", map[string]any{}})
	switch {
	case err != nil:
		return false, err
	case status == 200 || status == 403:
		return true, nil
	case status == 401:
		return false, nil
	}
	return false, ErrUnavailable
}

// CreateCopyKey first removes the copy keys an interrupted try left: only
// the mailbox can, and the broker knows a password of it only now.
func (p *stalwartJMAP) CreateCopyKey(ctx context.Context, address, password string) (copyKey, error) {
	const object = "x:AppPassword"
	ask := func(method string, args any, out any) error {
		err := p.askAs(ctx, address, password, object+method, args, out)
		if err == errKeyRefused {
			return ErrUnavailable
		}
		return err
	}
	var old struct {
		List []struct {
			ID          string `json:"id"`
			Description string `json:"description"`
		} `json:"list"`
	}
	if err := ask("/get", map[string]any{"ids": nil, "properties": []string{"description"}}, &old); err != nil {
		return copyKey{}, err
	}
	var ids []string
	for _, k := range old.List {
		if k.Description == copyKeyName {
			ids = append(ids, k.ID)
		}
	}
	if len(ids) > 0 {
		var gone jmapSet
		if err := ask("/set", map[string]any{"destroy": ids}, &gone); err != nil {
			return copyKey{}, err
		}
		if len(gone.Destroyed) != len(ids) {
			return copyKey{}, ErrUnavailable
		}
	}
	permissions := map[string]bool{}
	for _, name := range copyKeyPermissions {
		permissions[name] = true
	}
	until := time.Now().UTC().Add(copyKeyLife).Truncate(time.Second)
	var made struct {
		Created map[string]copyKey `json:"created"`
	}
	err := ask("/set", map[string]any{"create": map[string]any{"new": map[string]any{
		"description": copyKeyName,
		"expiresAt":   until.Format("2006-01-02T15:04:05Z"),
		"allowedIps":  map[string]bool{"127.0.0.1": true},
		"permissions": map[string]any{"@type": "Replace", "permissions": permissions},
	}}}, &made)
	if err != nil {
		return copyKey{}, err
	}
	key := made.Created["new"]
	if !stalwartID.MatchString(key.ID) || !stalwartSecret(key.Secret) {
		return copyKey{}, ErrUnavailable
	}
	key.Until = until
	return key, nil
}

// RemoveCopyKey signs in with the key: the broker's API key may not remove a
// mailbox's app password, and nobody here knows the mailbox's own. What
// Stalwart answers to the removal is not what counts. The sign-in after it
// is: 401 says that the secret opens nothing, be the key removed, ended or
// gone with its mailbox. 403 is no such word: the mailbox is suspended, and
// the key would work again afterwards.
func (p *stalwartJMAP) RemoveCopyKey(ctx context.Context, address string, key copyKey) error {
	var gone jmapSet
	if err := p.askAs(ctx, address, key.Secret, "x:AppPassword/set", map[string]any{"destroy": []string{key.ID}}, &gone); err != nil && err != errKeyRefused {
		return err
	}
	opens, err := p.SignsIn(ctx, address, key.Secret)
	if err == nil && opens {
		err = ErrUnavailable
	}
	return err
}

const (
	// maxDestroyed is how many objects Stalwart takes in one call; with more
	// it refuses the whole call.
	maxDestroyed = 500
	// maxSamples bounds the training samples of one mailbox that are read.
	maxSamples = 200_000
)

// TrainingSamples lists the messages of the mailbox that the spam filter of
// the whole server learns from: those in its Junk folder. Another mailbox's
// are not among them.
func (p *stalwartJMAP) TrainingSamples(ctx context.Context, address string, key copyKey) ([]string, error) {
	ids, seen := []string{}, map[string]bool{}
	for {
		var page struct {
			IDs []string `json:"ids"`
		}
		if err := p.askAs(ctx, address, key.Secret, "x:SpamTrainingSample/query", map[string]any{"position": len(ids)}, &page); err != nil {
			return nil, err
		}
		if len(page.IDs) == 0 {
			return ids, nil
		}
		for _, id := range page.IDs {
			if !stalwartID.MatchString(id) || seen[id] || len(ids) >= maxSamples {
				return nil, ErrUnavailable
			}
			seen[id] = true
			ids = append(ids, id)
		}
	}
}

// ForgetTrainingSamples removes these samples. The messages stay.
func (p *stalwartJMAP) ForgetTrainingSamples(ctx context.Context, address string, key copyKey, ids []string) error {
	for some := range slices.Chunk(ids, maxDestroyed) {
		var gone jmapSet
		if err := p.askAs(ctx, address, key.Secret, "x:SpamTrainingSample/set", map[string]any{"destroy": some}, &gone); err != nil {
			return err
		}
		for _, id := range some {
			if !slices.Contains(gone.Destroyed, id) && gone.NotDestroyed[id].Type != "notFound" {
				return ErrUnavailable
			}
		}
	}
	return nil
}

// ---- What a move keeps on this server --------------------------------------

// mailMoveDir is the folder <state>/mailmove, with a folder for each account
// and in it one for each mailbox: mailmove/<account id>/<name>/key. All are
// owner's 0700 and their files 0600 (root; tests their own user).
type mailMoveDir struct {
	state string
	owner int
}

const mailMoveFolder = "mailmove"

// open opens a mailbox's folder, and with make makes it when it is not there;
// without, the error is fs.ErrNotExist. No link is followed on the way.
func (d mailMoveDir) open(accountID, name string, make bool) (*os.File, error) {
	if !idPattern.MatchString(accountID) || !validMailboxName(name) {
		return nil, ErrInvalid
	}
	dir, err := openRootDir(d.state)
	if err != nil {
		return nil, ErrUnavailable
	}
	for _, part := range []string{mailMoveFolder, accountID, name} {
		made := error(nil)
		if make {
			if made = unix.Mkdirat(int(dir.Fd()), part, 0o700); made == nil {
				made = dir.Sync()
			}
		}
		missing := unix.Faccessat(int(dir.Fd()), part, unix.F_OK, unix.AT_SYMLINK_NOFOLLOW)
		next, err := openDirectoryAt(int(dir.Fd()), part)
		dir.Close()
		if err != nil && errors.Is(missing, unix.ENOENT) {
			return nil, fs.ErrNotExist
		}
		if err != nil || made != nil && !errors.Is(made, unix.EEXIST) {
			if err == nil {
				next.Close()
			}
			return nil, ErrUnavailable
		}
		dir = next
		if uid, _, mode, err := ownerOfHandle(dir); err != nil || uid != d.owner || mode != 0o700 {
			dir.Close()
			return nil, ErrUnavailable
		}
	}
	return dir, nil
}

// SaveKey keeps a mailbox's copy key, in place of an earlier one. It is on
// the disk when SaveKey returns.
func (d mailMoveDir) SaveKey(accountID, name string, key copyKey) error {
	dir, err := d.open(accountID, name, true)
	if err != nil {
		return err
	}
	defer dir.Close()
	raw, err := json.Marshal(key)
	if err != nil {
		return ErrUnavailable
	}
	if saveIn(dir, "key", append(raw, '\n')) != nil {
		return ErrUnavailable
	}
	return nil
}

// saveIn puts a file of the broker's own into dir in place of an earlier one,
// never through a link. It and its folder are on the disk when saveIn
// returns.
func saveIn(dir *os.File, name string, data []byte) error {
	tmp := name + ".sifruno-new"
	_ = unix.Unlinkat(int(dir.Fd()), tmp, 0)
	fd, err := unix.Openat(int(dir.Fd()), tmp, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0o600)
	if err != nil {
		return err
	}
	f := os.NewFile(uintptr(fd), tmp)
	_, err = f.Write(data)
	err = errors.Join(err, f.Sync(), f.Close())
	if err == nil {
		err = errors.Join(unix.Renameat(int(dir.Fd()), tmp, int(dir.Fd()), name), dir.Sync())
	}
	if err != nil {
		_ = unix.Unlinkat(int(dir.Fd()), tmp, 0)
	}
	return err
}

// Forget removes what the move of one mailbox keeps, or with name "" what
// the moves of all the account's mailboxes do.
func (d mailMoveDir) Forget(accountID, name string) error {
	if !idPattern.MatchString(accountID) || name != "" && !validMailboxName(name) {
		return ErrInvalid
	}
	if os.RemoveAll(filepath.Join(d.state, mailMoveFolder, accountID, name)) != nil {
		return ErrUnavailable
	}
	return nil
}
