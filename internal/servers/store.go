package servers

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"sifruno/internal/securestate"
)

// MaxServers is how many other servers one panel shows.
const MaxServers = 20

const (
	fileName     = "servers.json"
	maxFileBytes = 64 << 10
	maxName      = 64
)

// Server is one other server as it is saved. Token is the Look only API token
// made there; it is in this file and nowhere else.
type Server struct {
	ID string `json:"id"`
	// Name is what the admin calls it; "" shows the server's own name.
	Name string `json:"name"`
	// Address is its panel's address, https://host or https://host:port.
	Address string `json:"address"`
	Token   string `json:"token"`
}

// View is what may be shown of a saved server: everything but the token.
type View struct{ ID, Name, Address string }

// Saved is the list, and the revision a change must name.
type Saved struct {
	Revision uint64   `json:"revision"`
	Servers  []Server `json:"servers"`
}

// Views are the saved servers without their tokens.
func (s Saved) Views() []View {
	out := make([]View, len(s.Servers))
	for i, v := range s.Servers {
		out[i] = View{ID: v.ID, Name: v.Name, Address: v.Address}
	}
	return out
}

// Change is what an admin enters. Token nil keeps the saved one, which only a
// change that leaves the address as it was may do.
type Change struct {
	Name, Address string
	Token         *string
}

// FieldError is a change that cannot be saved; Reason follows the field's
// name in a sentence.
type FieldError struct{ Field, Reason string }

func (e *FieldError) Error() string { return "servers: " + e.Field + " " + e.Reason }

func field(name, reason string) error { return &FieldError{name, reason} }

var (
	// ErrStale: the list was saved after the caller read it.
	ErrStale = errors.New("servers: the list changed since it was read")
	// ErrUnreadable: the file is there and is not one the panel wrote. It is
	// never read as there being no other server.
	ErrUnreadable = errors.New("servers: the list cannot be read")
	// ErrMissing: no saved server has that ID.
	ErrMissing = errors.New("servers: no such server")
	// ErrFull: MaxServers are saved.
	ErrFull = errors.New("servers: the list is full")
)

var (
	tokenForm = regexp.MustCompile(`^sfr_[A-Za-z0-9_-]{43}$`)
	idForm    = regexp.MustCompile(`^[a-f0-9]{32}$`)
	hostForm  = regexp.MustCompile(`^[a-z0-9]([a-z0-9_-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9_-]{0,61}[a-z0-9])?)*$`)
)

// address checks a panel's address and writes it one way, so that the same
// server is not saved twice and a token's address can be compared.
func address(raw string) (string, error) {
	bad := field("address", "must be the address of that server's panel, such as https://panel.example.com.")
	raw = strings.TrimSpace(raw)
	if len(raw) > 300 || strings.ContainsFunc(raw, func(r rune) bool { return r <= ' ' || r >= 0x7f }) {
		return "", bad
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", bad
	}
	if u.Scheme == "http" {
		return "", field("address", "must start with https://: the token is never sent without encryption.")
	}
	if u.Scheme != "https" || u.User != nil || u.Opaque != "" || u.RawQuery != "" || u.ForceQuery || strings.Contains(raw, "#") || u.Path != "" && u.Path != "/" {
		return "", bad
	}
	host, port := strings.ToLower(u.Hostname()), u.Port()
	if ip, err := netip.ParseAddr(host); err == nil {
		if ip.Zone() != "" {
			return "", bad
		}
		host = ip.String()
	} else if !hostForm.MatchString(host) || len(host) > 253 {
		return "", bad
	}
	if port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 {
			return "", bad
		}
		port = strconv.Itoa(n)
	}
	switch {
	case port != "" && port != "443":
		host = net.JoinHostPort(host, port)
	case strings.Contains(host, ":"):
		host = "[" + host + "]"
	}
	return "https://" + host, nil
}

func cleanName(raw string) (string, error) {
	name := strings.TrimSpace(raw)
	if !utf8.ValidString(name) || utf8.RuneCountInString(name) > maxName || strings.ContainsFunc(name, func(r rune) bool { return !unicode.IsPrint(r) }) {
		return "", field("name", "must be at most 64 characters on one line.")
	}
	if strings.Contains(strings.ToLower(name), "sfr_") {
		return "", field("name", "looks like an API token: paste the token in its own field.")
	}
	return name, nil
}

// changed checks a change to old, the saved server ("" address for a new one).
func changed(c Change, old Server, list []Server) (Server, error) {
	out := Server{ID: old.ID}
	var err error
	if out.Name, err = cleanName(c.Name); err != nil {
		return out, err
	}
	if out.Address, err = address(c.Address); err != nil {
		return out, err
	}
	if slices.ContainsFunc(list, func(s Server) bool { return s.ID != old.ID && s.Address == out.Address }) {
		return out, field("address", "is already in the list.")
	}
	switch {
	case c.Token != nil && *c.Token != "":
		out.Token = strings.TrimSpace(*c.Token)
		if !tokenForm.MatchString(out.Token) {
			return out, field("token", "must be the whole API token, which starts with sfr_.")
		}
	case old.Address == "":
		return out, field("token", "is needed: create one with Look only access on the other server.")
	case old.Address != out.Address:
		// Otherwise whoever reaches the page could have the saved token sent
		// to a server of theirs.
		return out, field("token", "is needed again, because the address changed.")
	default:
		out.Token = old.Token
	}
	return out, nil
}

type file struct {
	Version int `json:"version"`
	Saved
}

// Store keeps the list in one file, and the second tokens (tokens.go) in
// another. One Store per folder.
type Store struct {
	dir string
	mu  sync.Mutex
	// rename puts a written file in place. A test makes it fail.
	rename func(from, to string) error
}

// Open makes or opens the store's private folder. The file is read on each
// Read, so a damaged one does not stop the panel from starting.
func Open(dir string) (*Store, error) {
	dir, err := securestate.Dir(dir)
	if err != nil {
		return nil, err
	}
	s := &Store{dir: dir, rename: os.Rename}
	// What a stop in the middle of a write left behind: it holds tokens.
	for _, name := range []string{fileName, manageFileName} {
		left, _ := filepath.Glob(filepath.Join(dir, name) + ".tmp-*")
		for _, path := range left {
			_ = os.Remove(path)
		}
	}
	// A release from before the second tokens may have removed a server, or
	// given it another address, and left its token. A file that cannot be read
	// stays for the admin.
	if saved, err := s.read(); err == nil {
		_, _ = s.keepManage(saved.Servers)
	}
	return s, nil
}

// Path is the file, for an admin's Technical details.
func (s *Store) Path() string { return filepath.Join(s.dir, fileName) }

// Read returns the list; a missing file is empty, revision 0.
func (s *Store) Read() (Saved, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.read()
}

func (s *Store) read() (Saved, error) {
	f, err := os.Open(s.Path())
	if errors.Is(err, os.ErrNotExist) {
		return Saved{}, nil
	}
	if err != nil {
		return Saved{}, ErrUnreadable
	}
	defer f.Close()
	info, err := f.Stat()
	// The errors never quote the file: it holds tokens.
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxFileBytes || runtime.GOOS != "windows" && info.Mode().Perm() != 0600 {
		return Saved{}, ErrUnreadable
	}
	var out file
	d := json.NewDecoder(io.LimitReader(f, maxFileBytes))
	d.DisallowUnknownFields()
	if d.Decode(&out) != nil || out.Version != 1 || out.Revision == 0 || len(out.Servers) > MaxServers {
		return Saved{}, ErrUnreadable
	}
	if _, err := d.Token(); err != io.EOF {
		return Saved{}, ErrUnreadable
	}
	seen := map[string]bool{}
	for _, v := range out.Servers {
		name, nameErr := cleanName(v.Name)
		to, addressErr := address(v.Address)
		if !idForm.MatchString(v.ID) || seen[v.ID] || nameErr != nil || name != v.Name || addressErr != nil || to != v.Address || !tokenForm.MatchString(v.Token) {
			return Saved{}, ErrUnreadable
		}
		seen[v.ID] = true
	}
	return out.Saved, nil
}

// update changes the list if expected is the saved revision.
func (s *Store) update(expected uint64, change func([]Server) ([]Server, error)) (Saved, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	saved, err := s.read()
	if err != nil {
		return Saved{}, err
	}
	if saved.Revision != expected {
		return Saved{}, ErrStale
	}
	before := slices.Clone(saved.Servers)
	list, err := change(saved.Servers)
	if err != nil {
		return Saved{}, err
	}
	// The second token of a server that is removed, or moves to another
	// address, goes first: a stop in between leaves no token behind.
	stays := func(v Server) bool {
		return slices.ContainsFunc(list, func(n Server) bool { return n.ID == v.ID && n.Address == v.Address })
	}
	dropped := false
	if slices.ContainsFunc(before, func(v Server) bool { return !stays(v) }) {
		if dropped, err = s.keepManage(list); err != nil {
			return Saved{}, err
		}
	}
	next := Saved{Revision: saved.Revision + 1, Servers: list}
	if err := s.write(next); err != nil {
		if dropped {
			return Saved{}, ErrTokenDropped
		}
		return Saved{}, err
	}
	return next, nil
}

func (s *Store) write(saved Saved) error {
	body, err := json.Marshal(file{Version: 1, Saved: saved})
	if err != nil || len(body) > maxFileBytes {
		return errors.New("servers: the list could not be encoded")
	}
	return s.replace(fileName, body)
}

// replace writes a file of the folder in one step.
func (s *Store) replace(name string, body []byte) error {
	tmp, err := os.CreateTemp(s.dir, name+".tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	err = errors.Join(tmp.Chmod(0600), func() error { _, err := tmp.Write(body); return err }(), tmp.Sync())
	if err = errors.Join(err, tmp.Close()); err != nil {
		return err
	}
	return s.rename(tmp.Name(), filepath.Join(s.dir, name))
}

// Add saves a new server.
func (s *Store) Add(c Change, expected uint64) (Saved, error) {
	return s.update(expected, func(list []Server) ([]Server, error) {
		if len(list) >= MaxServers {
			return nil, ErrFull
		}
		added, err := changed(c, Server{}, list)
		if err != nil {
			return nil, err
		}
		id := make([]byte, 16)
		if _, err := rand.Read(id); err != nil {
			return nil, err
		}
		added.ID = hex.EncodeToString(id)
		return append(list, added), nil
	})
}

// Change saves new values for one server.
func (s *Store) Change(id string, c Change, expected uint64) (Saved, error) {
	return s.update(expected, func(list []Server) ([]Server, error) {
		i := slices.IndexFunc(list, func(v Server) bool { return v.ID == id })
		if i < 0 {
			return nil, ErrMissing
		}
		next, err := changed(c, list[i], list)
		if err != nil {
			return nil, err
		}
		list[i] = next
		return list, nil
	})
}

// Remove forgets a server and its token.
func (s *Store) Remove(id string, expected uint64) (Saved, error) {
	return s.update(expected, func(list []Server) ([]Server, error) {
		i := slices.IndexFunc(list, func(v Server) bool { return v.ID == id })
		if i < 0 {
			return nil, ErrMissing
		}
		return slices.Delete(list, i, i+1), nil
	})
}
