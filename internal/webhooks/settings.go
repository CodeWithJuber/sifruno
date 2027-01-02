// Package webhooks tells an admin's other programs (billing, chat,
// automation) what happened on the panel: a website was created, a customer
// was turned off, a backup failed. Each message is one HTTPS request, signed
// as the open Standard Webhooks specification says
// (https://www.standardwebhooks.com), and sent under the rules of
// internal/webpost.
//
// Two files in one private folder keep it: the settings, with the secrets,
// and the queue of what is still to be sent. Alerts about the server's own
// faults are another thing with a webhook of its own (internal/alerts).
package webhooks

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"sifruno/internal/securestate"
	"sifruno/internal/webpost"
)

const (
	// MaxEndpoints is how many addresses can be told.
	MaxEndpoints = 5
	// MaxName is the longest name of an address, in characters.
	MaxName = 60
	// OldSecretFor is how long a replaced secret still signs beside the new
	// one, so that no message is refused while the program is given the new
	// one. Each of several replaced in that time does: the program may have
	// any of them, for a new one that was lost is replaced again.
	OldSecretFor = 24 * time.Hour
	// maxOldSecrets is how many do; one more drops the oldest.
	maxOldSecrets = 10

	settingsName     = "webhooks.json"
	maxSettingsBytes = 1 << 20
	secretPrefix     = "whsec_"
	secretBytes      = 32 // the specification: 24 to 64
)

// Endpoint is one program's address. Address and the secrets never leave the
// package but in a request to that address, and the secret once, when it is
// made.
type Endpoint struct {
	ID       string    `json:"id"`
	Name     string    `json:"name"`
	Address  string    `json:"address"`
	Events   []string  `json:"events"`
	On       bool      `json:"on"`
	Secret   string    `json:"secret"`
	SecretAt time.Time `json:"secret_at"`
	// Old are the replaced secrets, the oldest first.
	Old []OldSecret `json:"old,omitempty"`
}

// OldSecret is a replaced secret, and until when it still signs.
type OldSecret struct {
	Secret string    `json:"secret"`
	Until  time.Time `json:"until"`
}

// wants: the endpoint is on and its event is ticked.
func (e Endpoint) wants(event string) bool { return e.On && slices.Contains(e.Events, event) }

// secrets are those a message is signed with at a time, the newest first.
func (e Endpoint) secrets(now time.Time) []string {
	out := []string{e.Secret}
	for _, old := range slices.Backward(e.old(now)) {
		out = append(out, old.Secret)
	}
	return out
}

// old are the replaced secrets that still sign at a time, the oldest first.
func (e Endpoint) old(now time.Time) []OldSecret {
	var out []OldSecret
	for _, old := range e.Old {
		if now.Before(old.Until) {
			out = append(out, old)
		}
	}
	return out
}

type settings struct {
	Version   int        `json:"version"`
	Revision  uint64     `json:"revision"`
	Endpoints []Endpoint `json:"endpoints"`
}

func (s settings) find(id string) int {
	return slices.IndexFunc(s.Endpoints, func(e Endpoint) bool { return e.ID == id })
}

var (
	// ErrStale: the settings were saved by someone else after the revision
	// the save named; nothing was changed.
	ErrStale = errors.New("webhooks: the settings changed since they were read")
	// ErrUnreadable: the file is there but is not one this package wrote. It
	// is never read as empty, and nothing replaces it.
	ErrUnreadable = errors.New("webhooks: the saved settings could not be read")
	ErrNotFound   = errors.New("webhooks: there is no such address")
	ErrFull       = errors.New("webhooks: there are as many addresses as can be told")
	ErrName       = errors.New("webhooks: the name is empty, too long or has characters a name cannot have")
	ErrEvents     = errors.New("webhooks: no event is ticked, or one the panel does not send")
	// ErrAddress never holds the address.
	ErrAddress = webpost.ErrAddress
)

var validID = regexp.MustCompile(`^wh_[0-9a-f]{16}$`)

func randomHex(n int) string {
	b := make([]byte, n)
	rand.Read(b) // never fails (crypto/rand)
	return hex.EncodeToString(b)
}

func newSecret() string {
	b := make([]byte, secretBytes)
	rand.Read(b)
	return secretPrefix + base64.StdEncoding.EncodeToString(b)
}

// secretKey is what a secret signs with.
func secretKey(secret string) ([]byte, error) {
	key, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(secret, secretPrefix))
	if err != nil || len(key) < 24 || len(key) > 64 || !strings.HasPrefix(secret, secretPrefix) {
		return nil, errors.New("not a secret the panel made") // never the text
	}
	return key, nil
}

func cleanName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || !utf8.ValidString(name) || utf8.RuneCountInString(name) > MaxName || strings.ContainsFunc(name, func(r rune) bool { return !unicode.IsPrint(r) }) {
		return "", ErrName
	}
	return name, nil
}

// cleanEvents puts the ticked events in the order of Events, each once.
func cleanEvents(ticked []string) ([]string, error) {
	out := []string{}
	for _, e := range Events {
		if slices.Contains(ticked, e) {
			out = append(out, e)
		}
	}
	for _, e := range ticked {
		if !slices.Contains(Events, e) {
			return nil, ErrEvents
		}
	}
	if len(out) == 0 {
		return nil, ErrEvents
	}
	return out, nil
}

// Path is the settings file, for an admin's Technical details.
func (s *Service) Path() string { return filepath.Join(s.dir, settingsName) }

func (s *Service) readSettings() (settings, error) {
	raw, err := readPrivate(s.Path(), maxSettingsBytes)
	if errors.Is(err, os.ErrNotExist) {
		return settings{Version: 1}, nil
	}
	if err != nil {
		return settings{}, fmt.Errorf("%w: %v", ErrUnreadable, err)
	}
	var v settings
	// The reasons below quote no values, so no address or secret is in them.
	if err := strictJSON(raw, &v); err != nil {
		return settings{}, fmt.Errorf("%w: %v", ErrUnreadable, err)
	}
	if v.Version != 1 {
		return settings{}, fmt.Errorf("%w: version %d", ErrUnreadable, v.Version)
	}
	for i, e := range v.Endpoints {
		_, name := cleanName(e.Name)
		_, secret := secretKey(e.Secret)
		old := error(nil)
		for _, replaced := range e.Old {
			if _, err := secretKey(replaced.Secret); err != nil {
				old = err
			}
		}
		if !validID.MatchString(e.ID) || v.find(e.ID) != i || name != nil || secret != nil || old != nil || webpost.ValidAddress(e.Address) != nil {
			return settings{}, fmt.Errorf("%w: address number %d is not as the panel saves it", ErrUnreadable, i+1)
		}
	}
	return v, nil
}

// readPrivate reads a whole file of at most limit bytes.
func readPrivate(path string, limit int64) ([]byte, error) {
	if err := securestate.CheckPath(path); err != nil {
		return nil, err
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err == nil && int64(len(raw)) > limit {
		err = fmt.Errorf("larger than %d bytes", limit)
	}
	return raw, err
}

func strictJSON(raw []byte, v any) error {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(v) != nil {
		return errors.New("not the panel's JSON")
	}
	if d.More() {
		return errors.New("more than one JSON value")
	}
	return nil
}

// writePrivate replaces a file of the folder atomically: a new 0600 file,
// synced, then renamed over the old one, as internal/alerts does.
func writePrivate(dir, name string, raw []byte) error {
	path := filepath.Join(dir, name)
	if err := securestate.CheckPath(path); err != nil {
		return err
	}
	tmp := path + ".tmp-" + randomHex(8)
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
	if runtime.GOOS != "windows" {
		if d, err := os.Open(dir); err == nil {
			_ = d.Sync()
			_ = d.Close()
		}
	}
	return nil
}
