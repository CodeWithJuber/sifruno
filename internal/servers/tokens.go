package servers

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
)

// The second token of a server, with which this panel may change websites
// there. It is optional and has a file of its own: servers.json is read
// strictly, and a release from before this must still read its list. Each
// token is kept with the address it was given for and is used for that
// address only, so a list that an older release changed meanwhile cannot
// have it sent somewhere else.

const manageFileName = "manage.json"

// ErrManageUnreadable: the file of the second tokens is there and is not one
// the panel wrote.
var ErrManageUnreadable = errors.New("servers: the tokens for managing websites cannot be read")

// ErrTokenDropped: the list was not saved, and the second token of the server
// that was to be changed or removed is gone already.
var ErrTokenDropped = errors.New("servers: the list was not written, after the token for managing websites was dropped")

// ErrNoManage: no second token is saved for that server.
var ErrNoManage = errors.New("servers: no token for managing websites")

type manageToken struct {
	ID      string `json:"id"`
	Address string `json:"address"`
	Token   string `json:"token"`
}

type manageFile struct {
	Version int           `json:"version"`
	Tokens  []manageToken `json:"tokens"`
}

// Managed is a server this panel may change websites on. Token has Websites
// only access there.
type Managed struct {
	View
	Token string
}

// Host is the server's host name or internet address, without the port.
func (m Managed) Host() string {
	u, err := url.Parse(m.Address)
	if err != nil {
		return ""
	}
	return u.Hostname()
}

// ManagePath is the file, for an admin's Technical details.
func (s *Store) ManagePath() string { return filepath.Join(s.dir, manageFileName) }

func (s *Store) readManage() ([]manageToken, error) {
	f, err := os.Open(s.ManagePath())
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, ErrManageUnreadable
	}
	defer f.Close()
	info, err := f.Stat()
	// As for the list: the errors never quote the file.
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxFileBytes || runtime.GOOS != "windows" && info.Mode().Perm() != 0600 {
		return nil, ErrManageUnreadable
	}
	var out manageFile
	d := json.NewDecoder(io.LimitReader(f, maxFileBytes))
	d.DisallowUnknownFields()
	if d.Decode(&out) != nil || out.Version != 1 || len(out.Tokens) > MaxServers {
		return nil, ErrManageUnreadable
	}
	if _, err := d.Token(); err != io.EOF {
		return nil, ErrManageUnreadable
	}
	seen := map[string]bool{}
	for _, v := range out.Tokens {
		to, err := address(v.Address)
		if !idForm.MatchString(v.ID) || seen[v.ID] || err != nil || to != v.Address || !tokenForm.MatchString(v.Token) {
			return nil, ErrManageUnreadable
		}
		seen[v.ID] = true
	}
	return out.Tokens, nil
}

func (s *Store) writeManage(tokens []manageToken) error {
	if len(tokens) == 0 {
		if err := os.Remove(s.ManagePath()); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	body, err := json.Marshal(manageFile{Version: 1, Tokens: tokens})
	if err != nil || len(body) > maxFileBytes {
		return errors.New("servers: the tokens could not be encoded")
	}
	return s.replace(manageFileName, body)
}

// keepManage drops the second tokens whose server is not in list, or has
// another address there, and says whether there was one.
func (s *Store) keepManage(list []Server) (dropped bool, err error) {
	tokens, err := s.readManage()
	if err != nil {
		return false, err
	}
	kept := slices.DeleteFunc(slices.Clone(tokens), func(t manageToken) bool {
		return !slices.ContainsFunc(list, func(v Server) bool { return v.ID == t.ID && v.Address == t.Address })
	})
	if len(kept) == len(tokens) {
		return false, nil
	}
	return true, s.writeManage(kept)
}

// ManagedIDs are the servers that have a usable second token.
func (s *Store) ManagedIDs() (map[string]bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	saved, err := s.read()
	if err != nil {
		return nil, err
	}
	tokens, err := s.readManage()
	if err != nil {
		return nil, err
	}
	out := map[string]bool{}
	for _, v := range saved.Servers {
		if slices.ContainsFunc(tokens, func(t manageToken) bool { return t.ID == v.ID && t.Address == v.Address }) {
			out[v.ID] = true
		}
	}
	return out, nil
}

// Managed returns one server with its second token.
func (s *Store) Managed(id string) (Managed, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	saved, err := s.read()
	if err != nil {
		return Managed{}, err
	}
	i := slices.IndexFunc(saved.Servers, func(v Server) bool { return v.ID == id })
	if i < 0 {
		return Managed{}, ErrMissing
	}
	v := saved.Servers[i]
	tokens, err := s.readManage()
	if err != nil {
		return Managed{}, err
	}
	for _, t := range tokens {
		if t.ID == v.ID && t.Address == v.Address {
			return Managed{View: View{ID: v.ID, Name: v.Name, Address: v.Address}, Token: t.Token}, nil
		}
	}
	return Managed{}, ErrNoManage
}

// CheckManage says whether token may be offered as the second token of the
// saved server id, and returns that server. It sends and saves nothing.
func (s *Store) CheckManage(id, token string, expected uint64) (Managed, error) {
	saved, err := s.Read()
	if err != nil {
		return Managed{}, err
	}
	return manageable(saved, id, token, expected)
}

func manageable(saved Saved, id, token string, expected uint64) (Managed, error) {
	if saved.Revision != expected {
		return Managed{}, ErrStale
	}
	i := slices.IndexFunc(saved.Servers, func(v Server) bool { return v.ID == id })
	if i < 0 {
		return Managed{}, ErrMissing
	}
	v := saved.Servers[i]
	token = strings.TrimSpace(token)
	switch {
	case !tokenForm.MatchString(token):
		return Managed{}, field("token", "must be the whole API token, which starts with sfr_.")
	case token == v.Token:
		return Managed{}, field("token", "is the Look only token of this server. Create another one there, with Websites only access.")
	}
	return Managed{View: View{ID: v.ID, Name: v.Name, Address: v.Address}, Token: token}, nil
}

// SetManage saves the second token of a server, in place of the one it has.
// The list and its revision stay as they are.
func (s *Store) SetManage(id, token string, expected uint64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	saved, err := s.read()
	if err != nil {
		return err
	}
	m, err := manageable(saved, id, token, expected)
	if err != nil {
		return err
	}
	tokens, err := s.readManage()
	if err != nil {
		return err
	}
	tokens = slices.DeleteFunc(tokens, func(t manageToken) bool { return t.ID == id })
	return s.writeManage(append(tokens, manageToken{ID: id, Address: m.Address, Token: m.Token}))
}

// RemoveManage forgets the second token of a server.
func (s *Store) RemoveManage(id string, expected uint64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	saved, err := s.read()
	if err != nil {
		return err
	}
	if saved.Revision != expected {
		return ErrStale
	}
	tokens, err := s.readManage()
	if err != nil {
		return err
	}
	return s.writeManage(slices.DeleteFunc(tokens, func(t manageToken) bool { return t.ID == id }))
}

// What the other server answers a Websites only token that asks for the
// reading of the Servers page: the one thing that tells its access without
// changing anything there (operator.scopeWords). It is not a Look only token,
// so the answer is a refusal, and the refusal names the access it has.
const (
	websitesOnlyWords = "its access is Websites only"
	signInWords       = "its access is Websites and client sign-in"
)

// CheckToken asks the other server what access the token has. Only Websites
// only is taken: a token that can do more is not kept here. Nothing changes
// on that server.
func (c *Client) CheckToken(ctx context.Context, m Managed) *Refusal {
	got, _, err := c.send(ctx, m.Address, m.Token, request{method: http.MethodGet, path: lookPath, wait: Wait, most: maxAnswerBytes})
	if got.status == 0 || err != nil && got.status == http.StatusForbidden {
		return notDone(connectionProblem(err, Wait))
	}
	access := func(why, technical string) *Refusal {
		return &Refusal{ServerProblem: ServerProblem{Kind: "access", What: "This token has the wrong access", Why: why, Next: "On that server, create a token with Websites only access and paste it here.", Technical: technical}}
	}
	status := "GET " + lookPath + " answered " + strconv.Itoa(got.status)
	switch code := problemCode(got.body); {
	case got.status == http.StatusOK:
		return access("It can only look at that server, not change a website.", status)
	case got.status == http.StatusForbidden && code == "token_scope" && strings.Contains(problemDetail(got.body), websitesOnlyWords):
		return nil
	case got.status == http.StatusForbidden && code == "token_scope" && strings.Contains(problemDetail(got.body), signInWords):
		return access("It can also sign a website's customer in, which this panel does not need, so it is not kept here.", status+" "+code)
	case got.status == http.StatusForbidden && code == "token_not_look":
		return access("It can do everything an admin can on that server, so it is not kept here. Revoke it there.", status+" "+code)
	case got.status == http.StatusForbidden:
		return access("That server does not say what the token can do. It may run an older Sifruno.", status+" "+code)
	}
	return answered(got, err, "GET "+lookPath, Wait, reading)
}
