package hostaccounts

import (
	"context"
	"errors"
	"os"
	"os/user"
	"strconv"
)

const (
	// mailTLSDir and mailTLSFile are install.sh's: root's folder, which the
	// stalwart group may enter, and the certificate Stalwart reads there.
	mailTLSDir  = "/etc/stalwart/tls"
	mailTLSFile = "mail.pem"
)

// linuxMailTLS is the certificate's file on this server.
type linuxMailTLS struct {
	dir    string
	gid    func() (int, error) // the stalwart group's
	reload func(context.Context) error
}

// stalwartGID looks the group up at each write: the installer may make it
// after the broker started.
func stalwartGID() (int, error) {
	group, err := user.LookupGroup("stalwart")
	if err != nil {
		return 0, ErrUnavailable
	}
	return strconv.Atoi(group.Gid)
}

// open opens the folder: root's, with nothing for its group to write and
// nothing for others. A missing one is a server without mail.
func (m linuxMailTLS) open() (*os.File, error) {
	if _, err := os.Lstat(m.dir); errors.Is(err, os.ErrNotExist) {
		return nil, ErrEmailOff
	}
	dir, err := openRootDir(m.dir)
	if err != nil {
		return nil, ErrUnavailable
	}
	if uid, _, mode, err := ownerOfHandle(dir); err != nil || uid != 0 || mode&0027 != 0 {
		dir.Close()
		return nil, ErrUnavailable
	}
	return dir, nil
}

func (m linuxMailTLS) Read() ([]byte, error) {
	dir, err := m.open()
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	raw, meta, found, err := readAt(dir, mailTLSFile)
	if err != nil || !found || meta.uid != 0 || meta.mode&0027 != 0 {
		clear(raw)
		return nil, ErrUnavailable
	}
	return raw, nil
}

// Write replaces the file: root's, readable by the stalwart group alone.
func (m linuxMailTLS) Write(chainAndKey []byte) error {
	gid, err := m.gid()
	if err != nil || gid <= 0 {
		return ErrUnavailable
	}
	dir, err := m.open()
	if err != nil {
		return err
	}
	defer dir.Close()
	return writeAt(dir, mailTLSFile, chainAndKey, fileMeta{uid: 0, gid: gid, mode: 0640})
}

func (m linuxMailTLS) Reload(ctx context.Context) error { return m.reload(ctx) }
