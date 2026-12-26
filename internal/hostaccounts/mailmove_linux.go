package hostaccounts

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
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

// SignsIn asks for nothing (Core/echo): the status says it. Stalwart 1.3.2
// answers 401 to a wrong password, and 403 to the right one of a mailbox
// that may not sign in.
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
		call := jmapCall{object + method, args}
		status, raw, err := p.postAs(ctx, address, password, call)
		if err != nil {
			return err
		}
		if status != 200 {
			return ErrUnavailable
		}
		answers, err := jmapAnswers(raw, []jmapCall{call})
		if err != nil || json.Unmarshal(answers[0], out) != nil {
			return ErrUnavailable
		}
		return nil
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
	var made struct {
		Created map[string]copyKey `json:"created"`
	}
	err := ask("/set", map[string]any{"create": map[string]any{"new": map[string]any{
		"description": copyKeyName,
		"expiresAt":   time.Now().UTC().Add(copyKeyLife).Format("2006-01-02T15:04:05Z"),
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
	return key, nil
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

// open opens a mailbox's folder and makes it when it is not there. No link
// is followed on the way.
func (d mailMoveDir) open(accountID, name string) (*os.File, error) {
	if !idPattern.MatchString(accountID) || !validMailboxName(name) {
		return nil, ErrInvalid
	}
	dir, err := openRootDir(d.state)
	if err != nil {
		return nil, ErrUnavailable
	}
	for _, part := range []string{mailMoveFolder, accountID, name} {
		made := unix.Mkdirat(int(dir.Fd()), part, 0o700)
		if made == nil {
			made = dir.Sync()
		}
		next, err := openDirectoryAt(int(dir.Fd()), part)
		dir.Close()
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
	dir, err := d.open(accountID, name)
	if err != nil {
		return err
	}
	defer dir.Close()
	raw, err := json.Marshal(key)
	if err != nil {
		return ErrUnavailable
	}
	const tmp = "key.sifruno-new"
	_ = unix.Unlinkat(int(dir.Fd()), tmp, 0)
	fd, err := unix.Openat(int(dir.Fd()), tmp, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0o600)
	if err != nil {
		return ErrUnavailable
	}
	f := os.NewFile(uintptr(fd), tmp)
	_, err = f.Write(append(raw, '\n'))
	err = errors.Join(err, f.Sync(), f.Close())
	if err == nil {
		err = errors.Join(unix.Renameat(int(dir.Fd()), tmp, int(dir.Fd()), "key"), dir.Sync())
	}
	if err != nil {
		_ = unix.Unlinkat(int(dir.Fd()), tmp, 0)
		return ErrUnavailable
	}
	return nil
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
