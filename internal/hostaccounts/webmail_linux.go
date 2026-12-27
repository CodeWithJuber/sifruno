//go:build linux

package hostaccounts

import (
	"bytes"
	"context"
	"strings"
	"time"
)

// Webmail's fixed names on this server, all the installer's.
const (
	webmailSettings = "/etc/sifruno/webmail"
	// webmailCertFile, in webmailSettings, is public: everyone who connects
	// to the mail server is shown it. The folder opens for root and
	// webmail's group alone.
	webmailCertFile = "mail-cert.pem"
	webmailUser     = "sifwebmail"
	webmailPHP      = "/usr/local/lsws/lsphp83/bin/php"
	webmailScript   = "/usr/local/lib/sifruno/webmail/sifruno/forget.php"
	webmailLimit    = 20 * time.Second
)

type linuxWebmail struct {
	dir         string
	php, script string
	user        string
	limit       time.Duration
}

func newLinuxWebmail() linuxWebmail {
	return linuxWebmail{dir: webmailSettings, php: webmailPHP, script: webmailScript, user: webmailUser, limit: webmailLimit}
}

// Publish writes the chain where webmail reads it, unless it is there.
func (w linuxWebmail) Publish(chain []byte) error {
	dir, err := openRootDir(w.dir)
	if err != nil {
		return ErrUnavailable
	}
	defer dir.Close()
	if uid, _, mode, err := ownerOfHandle(dir); err != nil || uid != 0 || mode&0027 != 0 {
		return ErrUnavailable
	}
	want := fileMeta{uid: 0, gid: 0, mode: 0644}
	if now, meta, found, err := readAt(dir, webmailCertFile); err == nil && found && meta == want && bytes.Equal(now, chain) {
		return nil
	}
	return writeAt(dir, webmailCertFile, chain, want)
}

// Forget runs webmail's own script as webmail's user, which owns the data:
// a fixed command with the address on its input, never in its arguments,
// which every user of the server can read.
func (w linuxWebmail) Forget(ctx context.Context, address string) error {
	if !validWebmailAddress(address) {
		return ErrInvalid
	}
	if !rootProgram(w.php) {
		return ErrUnavailable
	}
	if _, err := trustedFile(w.script, false); err != nil {
		return ErrUnavailable
	}
	users, err := systemUsers()
	if err != nil {
		return ErrUnavailable
	}
	uid, gid, ok := webmailIdentity(users, w.user)
	if !ok {
		return ErrUnavailable
	}
	_, code, err := runBackupCommand(ctx, backupCommand{
		path: w.php, args: []string{w.script}, dir: "/",
		env: []string{"PATH=/usr/bin:/bin", "LANG=C", "LC_ALL=C"},
		uid: uid, gid: gid, limit: w.limit, stdin: strings.NewReader(address + "\n"),
	})
	if err != nil || code != 0 {
		return ErrUnavailable
	}
	return nil
}

// webmailIdentity finds webmail's user, named once: a system user, so never
// root or an ID the broker gives to websites.
func webmailIdentity(users []nativeUser, name string) (uid, gid int, ok bool) {
	for _, u := range users {
		if u.Username != name {
			continue
		}
		if ok || u.UID <= 0 || u.GID <= 0 || (u.UID >= firstAccountID && u.UID <= lastAccountID) || (u.GID >= firstAccountID && u.GID <= lastAccountID) {
			return 0, 0, false
		}
		uid, gid, ok = u.UID, u.GID, true
	}
	return uid, gid, ok
}
