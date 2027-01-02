// Package brand keeps the brand customers see in the panel in place of
// Sifruno's: a name, a logo, where to ask for help and an accent colour. An
// admin sets the server's, and a reseller its own for its own customers. Each
// is one private JSON file in the panel's own state folder; the Panel helper
// has no part in it. Who sees which is the API's to decide
// (internal/api/brand.go).
package brand

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"sifruno/internal/hostcontact"
	"sifruno/internal/securestate"
)

// The longest the name and the support address may be, in bytes. The name's
// is the one of the host's own name, which it stands in for.
const (
	MaxName    = hostcontact.MaxName
	MaxSupport = 2048
)

// maxFileBytes bounds what a read takes from a file: the largest logo in
// base64, and the rest.
const maxFileBytes = 400 << 10

// Brand is what customers see. Without a Name nothing is set, and the panel
// shows Sifruno's own; the other fields are then empty too.
type Brand struct {
	Name string `json:"name"`
	// Support is where customers ask for help: a page (https:// or http://)
	// or an email address (mailto:).
	Support string `json:"support,omitempty"`
	// Accent is #rrggbb in lower case.
	Accent string `json:"accent,omitempty"`
	// Logo is a PNG this package wrote itself (cleanLogo).
	Logo []byte `json:"logo,omitempty"`
}

// Set reports whether there is a brand at all.
func (b Brand) Set() bool { return b.Name != "" }

// Contact is the brand as the host's name and contact, for the customers to
// whom the brand's owner is the host.
func (b Brand) Contact() hostcontact.Contact { return b.Over(hostcontact.Contact{}) }

// Over is the host's name and contact with the brand's in their place, as far
// as the brand has them.
func (b Brand) Over(c hostcontact.Contact) hostcontact.Contact {
	if b.Name != "" {
		c.Name = b.Name
	}
	if email, ok := strings.CutPrefix(b.Support, "mailto:"); ok {
		c.Email = email
	} else if b.Support != "" {
		c.URL = b.Support
	}
	return c
}

// Saved is a Brand as stored, with the revision a save must name. Revision 0
// is one that was never saved.
type Saved struct {
	Brand
	Revision uint64
}

// Owner is whose brand: the server's (the zero Owner), or a reseller's, by
// its login and when that login was made. A login that gets the same name
// after the first was removed is another login, and has no brand yet.
type Owner struct {
	Reseller string
	Since    time.Time
}

// Change is a save: the whole brand but for a Logo of nil, which keeps the
// saved one. An empty Logo takes it away.
type Change struct {
	Name, Support, Accent string
	Logo                  *[]byte
}

// file is a record on disk.
type file struct {
	Version  int       `json:"version"`
	Reseller string    `json:"reseller,omitempty"`
	Since    time.Time `json:"since,omitzero"`
	Revision uint64    `json:"revision"`
	Brand    Brand     `json:"brand"`
}

// FieldError is a field the brand cannot have, and why, in words a person
// reads.
type FieldError struct {
	Field string // name, support, accent or logo
	Why   string
}

func (e *FieldError) Error() string { return e.Why }

var (
	// ErrStale: the brand was saved by someone else after the revision the
	// save named; nothing was changed.
	ErrStale = errors.New("brand: the brand changed since it was read")
	// ErrUnreadable: the file is there but is not a record this package
	// wrote. It is never read as no brand, and a save does not replace it.
	ErrUnreadable = errors.New("brand: the saved brand could not be read")
)

// validate checks every field but the logo. The server refuses rather than
// repairs; the panel trims before it sends. web/src/lib/brand.ts says the
// same.
func validate(b Brand) error {
	if err := validName(b.Name); err != nil {
		return err
	}
	if err := validSupport(b.Support); err != nil {
		return err
	}
	return validAccent(b.Accent)
}

// validName takes one line of plain text. Marks that only change how the text
// around them is drawn are refused, since they can make one name read as
// another; the joiners that Persian and Hindi words need are not.
func validName(s string) error {
	no := func(why string) error { return &FieldError{"name", why} }
	switch {
	case s == "":
		return no("Enter the name customers see.")
	case !utf8.ValidString(s):
		return no("The name is not valid text.")
	case len(s) > MaxName:
		return no(fmt.Sprintf("The name is longer than %d bytes. Shorten it.", MaxName))
	case strings.TrimSpace(s) != s:
		return no("The name starts or ends with a space.")
	case strings.ContainsFunc(s, func(r rune) bool {
		return unicode.IsControl(r) || unicode.In(r, unicode.Zl, unicode.Zp) || unicode.Is(unicode.Cf, r) && r != '\u200c' && r != '\u200d'
	}):
		return no("The name has a hidden character. Write it again without it.")
	case !strings.ContainsFunc(s, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsNumber(r) }):
		return no("The name needs at least one letter or number.")
	}
	return nil
}

const supportWhy = "The support link must be a whole https:// or http:// address, or an email address."

// An address a mailto: link takes as it is: no "?", "&" or "#", which would
// end it or add a subject, and no "%", which could hide them.
var mailAddress = regexp.MustCompile(`^[A-Za-z0-9.!$'*+/=^_{|}~-]+@[A-Za-z0-9-]+(\.[A-Za-z0-9-]+)*$`)

// validSupport takes only what may become a link a customer opens: never
// javascript:, data: or a relative address. Backslashes and spaces are refused
// because browsers read them differently from Go.
func validSupport(s string) error {
	no := &FieldError{"support", supportWhy}
	if s == "" {
		return nil
	}
	if len(s) > MaxSupport {
		return &FieldError{"support", fmt.Sprintf("The support link is longer than %d bytes.", MaxSupport)}
	}
	if !utf8.ValidString(s) || strings.Contains(s, "\\") || strings.ContainsFunc(s, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) || unicode.Is(unicode.Cf, r) }) {
		return no
	}
	if address, ok := strings.CutPrefix(s, "mailto:"); ok {
		if len(address) > hostcontact.MaxEmail || !mailAddress.MatchString(address) {
			return no
		}
		return nil
	}
	if !strings.HasPrefix(s, "https://") && !strings.HasPrefix(s, "http://") {
		return no
	}
	u, err := url.Parse(s)
	if err != nil || u.Opaque != "" || u.User != nil || u.Hostname() == "" {
		return no
	}
	return nil
}

// Store keeps the brands, a file each, in one private folder. One Store per
// folder: its mutex orders reads and saves within the panel.
type Store struct {
	dir string
	mu  sync.Mutex
	// read has each file as it was last read, so that the sign-in page, which
	// anybody may ask for, costs no more than a look at the file's date.
	read map[string]cached
}

type cached struct {
	size int64
	at   time.Time
	file file
}

// Open makes or opens the store's private folder (0700). A brand is read when
// it is asked for, so a file that cannot be read does not stop the panel from
// starting: its owner sees the problem where it is set.
func Open(dir string) (*Store, error) {
	dir, err := securestate.Dir(dir)
	if err != nil {
		return nil, err
	}
	return &Store{dir: dir, read: map[string]cached{}}, nil
}

// A panel login's form (internal/operator); nothing else becomes a file's
// name.
var resellerName = regexp.MustCompile(`^[a-z][a-z0-9._-]{2,31}$`)

// Path is the owner's file, for an admin's Technical details.
func (s *Store) Path(o Owner) string { return filepath.Join(s.dir, fileName(o)) }

func fileName(o Owner) string {
	if o.Reseller == "" {
		return "server.json"
	}
	return "reseller-" + o.Reseller + ".json"
}

// Read returns the owner's brand. A missing file, and one of a login that had
// the reseller's name before, is no brand at revision 0; a file that cannot be
// read is ErrUnreadable.
func (s *Store) Read(o Owner) (Saved, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.load(o)
}

// Save replaces the owner's brand when expected is the saved revision, and
// returns it at the next one. A stale revision is ErrStale; a field the brand
// cannot have is a *FieldError; an unreadable file is ErrUnreadable and stays
// as it is.
func (s *Store) Save(o Owner, c Change, expected uint64) (Saved, error) {
	next := Brand{Name: c.Name, Support: c.Support, Accent: strings.ToLower(c.Accent)}
	if err := validate(next); err != nil {
		return Saved{}, err
	}
	if c.Logo != nil && len(*c.Logo) > 0 {
		logo, err := cleanLogo(*c.Logo)
		if err != nil {
			return Saved{}, err
		}
		next.Logo = logo
	}
	return s.replace(o, expected, func(saved Brand) Brand {
		if c.Logo == nil {
			next.Logo = saved.Logo
		}
		return next
	})
}

// Reset takes the owner's brand away, its logo included, under the same rule
// for expected.
func (s *Store) Reset(o Owner, expected uint64) (Saved, error) {
	return s.replace(o, expected, func(Brand) Brand { return Brand{} })
}

func (s *Store) replace(o Owner, expected uint64, with func(Brand) Brand) (Saved, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	current, err := s.load(o)
	if err != nil {
		return Saved{}, err
	}
	if current.Revision != expected {
		return current, ErrStale
	}
	next := Saved{Brand: with(current.Brand), Revision: current.Revision + 1}
	raw, err := json.MarshalIndent(file{Version: 1, Reseller: o.Reseller, Since: o.Since, Revision: next.Revision, Brand: next.Brand}, "", "  ")
	if err != nil {
		return Saved{}, err
	}
	delete(s.read, fileName(o))
	if err := s.write(fileName(o), append(raw, '\n')); err != nil {
		return Saved{}, err
	}
	return next, nil
}

func (s *Store) load(o Owner) (Saved, error) {
	if o.Reseller != "" && !resellerName.MatchString(o.Reseller) {
		return Saved{}, fmt.Errorf("%w: %q is not a login", ErrUnreadable, o.Reseller)
	}
	v, found, err := s.loadFile(fileName(o))
	if err != nil {
		return Saved{}, err
	}
	if !found || o.Reseller != "" && !v.Since.Equal(o.Since) {
		return Saved{}, nil
	}
	if v.Reseller != o.Reseller {
		return Saved{}, fmt.Errorf("%w: it is another login's", ErrUnreadable)
	}
	return Saved{Brand: v.Brand, Revision: v.Revision}, nil
}

func (s *Store) loadFile(name string) (file, bool, error) {
	no := func(format string, args ...any) (file, bool, error) {
		return file{}, false, fmt.Errorf("%w: %s", ErrUnreadable, fmt.Sprintf(format, args...))
	}
	path := filepath.Join(s.dir, name)
	if err := securestate.CheckPath(path); err != nil {
		return no("%v", err)
	}
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return file{}, false, nil
	}
	if err != nil {
		return no("%v", err)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return no("%v", err)
	}
	if c, ok := s.read[name]; ok && c.size == info.Size() && c.at.Equal(info.ModTime()) {
		return c.file, true, nil
	}
	raw, err := io.ReadAll(io.LimitReader(f, maxFileBytes+1))
	if err != nil {
		return no("%v", err)
	}
	if len(raw) > maxFileBytes {
		return no("larger than %d bytes", maxFileBytes)
	}
	var v file
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(&v); err != nil {
		return no("%v", err)
	}
	if d.More() {
		return no("more than one JSON value")
	}
	if v.Version != 1 || v.Revision == 0 {
		return no("version %d, revision %d", v.Version, v.Revision)
	}
	if v.Brand.Set() {
		if err := validate(v.Brand); err != nil {
			return no("%v", err)
		}
		if len(v.Brand.Logo) > 0 {
			if len(v.Brand.Logo) > maxKept {
				return no("a logo of %d bytes", len(v.Brand.Logo))
			}
			if err := checkLogo(v.Brand.Logo); err != nil {
				return no("%v", err)
			}
		}
	} else if v.Brand.Support != "" || v.Brand.Accent != "" || len(v.Brand.Logo) > 0 {
		return no("a brand without a name")
	}
	s.read[name] = cached{size: info.Size(), at: info.ModTime(), file: v}
	return v, true, nil
}

// write replaces a file atomically: a new 0600 file in the same folder,
// synced, then renamed over the old one, as internal/hostcontact does.
func (s *Store) write(name string, raw []byte) error {
	path := filepath.Join(s.dir, name)
	if err := securestate.CheckPath(path); err != nil {
		return err
	}
	suffix := make([]byte, 8)
	if _, err := rand.Read(suffix); err != nil {
		return err
	}
	tmp := path + ".tmp-" + hex.EncodeToString(suffix)
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	err = f.Chmod(0600)
	if err == nil {
		_, err = f.Write(raw)
	}
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Rename(tmp, path)
	}
	if err != nil {
		_ = os.Remove(tmp)
		return err
	}
	syncDir(s.dir)
	return nil
}

// syncDir makes the rename durable where the platform allows it.
func syncDir(dir string) {
	if runtime.GOOS == "windows" {
		return
	}
	if d, err := os.Open(dir); err == nil {
		_ = d.Sync()
		_ = d.Close()
	}
}
