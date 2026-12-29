package whmapi

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sync"
	"syscall"
	"time"

	"github.com/gofrs/flock"
)

// TokenInfo is the public metadata of an issued API token. The token value
// itself is never stored in clear and never listed.
type TokenInfo struct {
	Name       string `json:"name"`
	User       string `json:"user"`
	CreateTime int64  `json:"create_time"`
}

type tokenRecord struct {
	User       string `json:"user"`
	SHA256     string `json:"sha256"`
	CreateTime int64  `json:"create_time"`
}

type tokenFile struct {
	Tokens map[string]tokenRecord `json:"tokens"`
}

var (
	ErrTokenConflict    = errors.New("whmapi: token name already exists")
	ErrInvalidTokenName = errors.New("whmapi: invalid token name")
)

// Observed on the reference: names are ≤50 chars from a-z A-Z 0-9 _ -
var tokenNamePattern = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,50}$`)

// TokenStore is a persistent, hashed WHM API token store. Tokens are stored
// as SHA-256 digests; the plaintext is returned exactly once at creation.
//
// Two programs use one file: the panel, as its own user, and panelctl, which
// an operator runs as root. The file says which tokens are good, and the
// store accepts no token whenever the file does not say so: when it is not
// there, cannot be read or is damaged. A token revoked with panelctl
// therefore ends at the panel's next request.
type TokenStore struct {
	mu     sync.RWMutex
	path   string // empty = in-memory (tests)
	tokens map[string]tokenRecord
	// from is the file tokens were read from; nil when none was.
	from os.FileInfo
	log  io.Writer // the panel's, for failed; nil = says nothing
	// failed is why the file could not be read, as last logged.
	failed string
}

// OpenTokenStore reads the token file at path, for panelctl. A missing file
// is an empty store, not an error. Run as root, it gives the panel back a
// file that an earlier release left to root (giveToFolder).
func OpenTokenStore(path string) (*TokenStore, error) {
	if path == "" {
		return nil, errors.New("whmapi: token store path required")
	}
	s := &TokenStore{path: path, tokens: map[string]tokenRecord{}}
	if err := s.load(); err != nil {
		return nil, err
	}
	return s, nil
}

// ServeTokenStore is the panel's store of the token file at path. A file it
// cannot read stops the WHM API, not the panel: no token is accepted until
// the file can be read, and log gets one line that says why.
func ServeTokenStore(path string, log io.Writer) *TokenStore {
	s := &TokenStore{path: path, tokens: map[string]tokenRecord{}, log: log}
	s.loadAndLog()
	return s
}

// load brings tokens in line with the file. After an error the store holds
// no token. Callers hold the write lock.
func (s *TokenStore) load() error {
	if s.path == "" {
		return nil
	}
	info, err := os.Lstat(s.path)
	if err == nil && s.from != nil && unchanged(info, s.from) {
		return nil
	}
	s.tokens, s.from = map[string]tokenRecord{}, nil
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	f, err := os.OpenFile(s.path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	if info, err = f.Stat(); err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("whmapi: token store %s: not a regular file", s.path)
	}
	raw, err := io.ReadAll(io.LimitReader(f, maxTokenFile+1))
	if err != nil {
		return err
	}
	if len(raw) > maxTokenFile {
		return fmt.Errorf("whmapi: token store %s: too large", s.path)
	}
	var in tokenFile
	if err := json.Unmarshal(raw, &in); err != nil {
		return fmt.Errorf("whmapi: token store %s: %w", s.path, err)
	}
	// An empty list is written as {}, never left out.
	if in.Tokens == nil {
		return fmt.Errorf("whmapi: token store %s: not a list of tokens", s.path)
	}
	// In order, so that one damaged file gives one error, logged once.
	for _, name := range slices.Sorted(maps.Keys(in.Tokens)) {
		if rec := in.Tokens[name]; !tokenNamePattern.MatchString(name) || rec.User == "" || len(rec.SHA256) != 64 {
			return fmt.Errorf("whmapi: token store %s: entry %q invalid", s.path, name)
		}
	}
	// Only a list of tokens is given away, never another file under its name.
	if err := giveToFolder(f, filepath.Dir(s.path)); err != nil {
		return err
	}
	s.tokens, s.from = in.Tokens, info
	return nil
}

// unchanged says whether a and b are one file with nothing done to it in
// between: a change of its owner or mode counts too, which only the inode's
// own time shows.
func unchanged(a, b os.FileInfo) bool {
	x, y := a.Sys().(*syscall.Stat_t), b.Sys().(*syscall.Stat_t)
	return os.SameFile(a, b) && x.Ctim == y.Ctim && x.Size == y.Size
}

// maxTokenFile bounds what is read; a token takes about 150 bytes.
const maxTokenFile = 4 << 20

// tokenLockWait bounds the wait for another program's change, which takes
// milliseconds; a variable for the tests.
var tokenLockWait = 10 * time.Second

// loadAndLog is load for the panel, which has no one to answer the error to:
// it logs it, once until it changes. Callers hold the write lock.
func (s *TokenStore) loadAndLog() {
	err := s.load()
	if err == nil {
		s.failed = ""
		return
	}
	if err.Error() == s.failed || s.log == nil {
		return
	}
	s.failed = err.Error()
	fmt.Fprintf(s.log, "sifruno: the WHM API accepts no token, because the list of tokens cannot be read: %v. If root owns the file, run \"panelctl whm-token list\" as root with the panel's --state: it gives the file back to the panel. If the file is damaged, remove it and make new tokens. The rest of the panel works.\n", err)
}

// NewMemoryTokenStore returns a non-persistent store for tests.
func NewMemoryTokenStore() *TokenStore {
	return &TokenStore{tokens: map[string]tokenRecord{}}
}

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// Authenticate implements Authenticator: constant-time digest comparison.
func (s *TokenStore) Authenticate(user, credential string) bool {
	if user == "" || credential == "" {
		return false
	}
	digest := hashToken(credential)
	s.mu.Lock()
	s.loadAndLog()
	s.mu.Unlock()
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, rec := range s.tokens {
		if rec.User == user && subtle.ConstantTimeCompare([]byte(rec.SHA256), []byte(digest)) == 1 {
			return true
		}
	}
	return false
}

const tokenAlphabet = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"

// Create issues a new 64-character token, stores only its digest and returns
// the plaintext once. Duplicate names and invalid names are refused with the
// observed reference error wording handled by the caller.
func (s *TokenStore) Create(user, name string) (string, TokenInfo, error) {
	if user == "" {
		return "", TokenInfo{}, errors.New("whmapi: token user required")
	}
	if !tokenNamePattern.MatchString(name) {
		return "", TokenInfo{}, ErrInvalidTokenName
	}
	raw := make([]byte, 64)
	if _, err := rand.Read(raw); err != nil {
		return "", TokenInfo{}, err
	}
	out := make([]byte, 64)
	for i, v := range raw {
		out[i] = tokenAlphabet[int(v)%len(tokenAlphabet)]
	}
	token := string(out)
	info := TokenInfo{Name: name, User: user, CreateTime: time.Now().Unix()}
	err := s.change(func(tokens map[string]tokenRecord) error {
		if _, exists := tokens[name]; exists {
			return ErrTokenConflict
		}
		tokens[name] = tokenRecord{User: user, SHA256: hashToken(token), CreateTime: info.CreateTime}
		return nil
	})
	if err != nil {
		return "", TokenInfo{}, err
	}
	return token, info, nil
}

// Revoke removes a token by name. It is idempotent, matching the observed
// reference behavior (repeat revoke returns success).
func (s *TokenStore) Revoke(name string) error {
	return s.change(func(tokens map[string]tokenRecord) error {
		delete(tokens, name)
		return nil
	})
}

// List returns public metadata for every issued token, names sorted for
// stable output. No digests or plaintext are exposed.
func (s *TokenStore) List() []TokenInfo {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]TokenInfo, 0, len(s.tokens))
	for name, rec := range s.tokens {
		out = append(out, TokenInfo{Name: name, User: rec.User, CreateTime: rec.CreateTime})
	}
	return out
}

// change makes one change to the tokens: under a lock the panel and panelctl
// share, it reads the file again, so neither writes over what the other one
// just changed, and puts a new file in its place, which belongs to whoever
// owns the folder, the panel's user, also when root writes it
// (giveToFolder). A failure before that leaves the file as it was.
func (s *TokenStore) change(edit func(map[string]tokenRecord) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.path == "" {
		return edit(s.tokens)
	}
	dir := filepath.Dir(s.path)
	// The folder itself is locked: a lock file made by root would be one
	// more file the panel cannot open.
	lock := flock.New(dir, flock.SetFlag(os.O_RDONLY))
	ctx, cancel := context.WithTimeout(context.Background(), tokenLockWait)
	defer cancel()
	if _, err := lock.TryLockContext(ctx, 20*time.Millisecond); errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("whmapi: token store %s: another program has held the lock on its folder for %v, so nothing was changed; try again", s.path, tokenLockWait)
	} else if err != nil {
		return err
	}
	defer lock.Unlock()
	if err := s.load(); err != nil {
		return err
	}
	next := maps.Clone(s.tokens)
	if err := edit(next); err != nil {
		return err
	}
	raw, err := json.Marshal(tokenFile{Tokens: next})
	if err != nil {
		return err
	}
	// The name is free or an interrupted write's. O_EXCL follows no link,
	// so nobody who may write in the folder can send root's write elsewhere.
	tmp := s.path + ".tmp"
	if err := os.Remove(tmp); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	_, err = f.Write(raw)
	err = errors.Join(err, giveToFolder(f, dir), f.Sync())
	if err = errors.Join(err, f.Close()); err == nil {
		err = os.Rename(tmp, s.path)
	}
	if err != nil {
		os.Remove(tmp)
		return err
	}
	// The change stands from here on; the next request reads the file.
	s.tokens, s.from = next, nil
	// Earlier releases' lock file, which may be root's.
	_ = os.Remove(s.path + ".lock")
	// Without this a power failure could bring a revoked token back.
	folder, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer folder.Close()
	return folder.Sync()
}

// giveToFolder makes f belong to the owner and group of dir, the panel's
// state folder. Only root can and needs to. The panel's user may write in
// dir, so f is changed through its handle, and not when it has another name
// too, which could be a file of someone else's elsewhere.
func giveToFolder(f *os.File, dir string) error {
	if os.Geteuid() != 0 {
		return nil
	}
	var file, folder syscall.Stat_t
	if err := errors.Join(syscall.Fstat(int(f.Fd()), &file), syscall.Stat(dir, &folder)); err != nil {
		return err
	}
	if file.Uid == folder.Uid && file.Gid == folder.Gid {
		return nil
	}
	if file.Nlink != 1 {
		return fmt.Errorf("whmapi: %s has more than one name", f.Name())
	}
	return f.Chown(int(folder.Uid), int(folder.Gid))
}
