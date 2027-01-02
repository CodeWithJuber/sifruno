package gitpreviews

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"time"

	"sifruno/internal/securestate"
	"sifruno/internal/sitefiles"
)

const (
	fileName     = "previews.json"
	maxFileBytes = 8 << 20
)

// Site is one website whose pull requests have previews, as it is kept.
type Site struct {
	Domain string    `json:"domain"`
	Since  time.Time `json:"since"`
	// Off: the previews are being taken away, and then the website is
	// forgotten.
	Off bool `json:"off,omitempty"`
	// User and Password open every preview of the website. The panel shows
	// them to whoever may open the website's Git page, so it has to keep the
	// password as it is; the web server has only its hash.
	User     string `json:"user"`
	Password string `json:"password"`
	// URL is the repository the previews come from; another one in the
	// website's settings takes them all away. Folder and Into are the other
	// settings the previews were made with; others have each made again.
	URL      string    `json:"url,omitempty"`
	Folder   string    `json:"folder,omitempty"`
	Into     string    `json:"into,omitempty"`
	Problem  *Problem  `json:"problem,omitempty"`
	Previews []Preview `json:"previews,omitempty"`
	// Ended are the branches whose preview was taken away while the pull
	// request was still there. Another commit brings the preview back.
	Ended map[string]Ended `json:"ended,omitempty"`
	// Made is when each new preview of the last 24 hours was made
	// (MaxPerDay), the oldest first.
	Made []time.Time `json:"made,omitempty"`
}

// Ended is what is left of a preview that was taken away by age or by hand.
type Ended struct {
	Number int    `json:"number"`
	Commit string `json:"commit"`
	Why    string `json:"why"` // RemovingAge or EndedByHand
}

// Preview is one preview: a hosting account of its own. It is written down
// with its names before the account is made, so a panel that stops at any
// moment finds the account again.
type Preview struct {
	Number   int    `json:"number"`
	Branch   string `json:"branch"`
	Username string `json:"username"`
	Domain   string `json:"domain"`
	// AccountID is known once the account was seen on the server.
	AccountID string `json:"account_id,omitempty"`
	// Commit is the branch's newest commit, and Moved when it was first seen.
	Commit string    `json:"commit"`
	Moved  time.Time `json:"moved"`
	// Live is the commit whose files the preview has, since Updated.
	Live       string    `json:"live,omitempty"`
	Subject    string    `json:"subject,omitempty"`
	Updated    time.Time `json:"updated,omitzero"`
	Submodules int       `json:"submodules,omitempty"`
	LFS        bool      `json:"lfs,omitempty"`
	Links      int       `json:"links,omitempty"`
	Secure     bool      `json:"secure,omitempty"`
	// Suspended: the panel suspended it with its website, and resumes it with
	// it. A View says so of one that somebody suspended by hand, too.
	Suspended bool `json:"suspended,omitempty"`
	// Missed is how many looks in a row did not find the pull request.
	Missed int `json:"missed,omitempty"`
	// Removing is why the preview is being taken away.
	Removing string   `json:"removing,omitempty"`
	Problem  *Problem `json:"problem,omitempty"`
}

// Problem is what the last try ended in, since the first in a row that ended
// so: a code of sitefiles, or one of this package.
type Problem struct {
	Code   string    `json:"code"`
	Detail string    `json:"detail,omitempty"`
	Since  time.Time `json:"since"`
}

type file struct {
	Version  int             `json:"version"`
	Websites map[string]Site `json:"websites"`
}

// ErrUnreadable: the file is there but is not a record this package wrote.
var ErrUnreadable = errors.New("gitpreviews: the saved list of previews could not be read")

var (
	accountID    = regexp.MustCompile(`^[a-f0-9]{32}$`)
	commitID     = regexp.MustCompile(`^[a-f0-9]{40}$`)
	userName     = regexp.MustCompile(`^pv[a-f0-9]{8}$`)
	previewName  = regexp.MustCompile(`^pr[1-9][0-9]{0,8}-[a-f0-9]{6}\.[0-9]{1,3}-[0-9]{1,3}-[0-9]{1,3}-[0-9]{1,3}\.sslip\.io$`)
	passwordText = regexp.MustCompile(`^[a-z0-9]{20}$`)
	problemCode  = regexp.MustCompile(`^[a-z_]{1,40}$`)
)

func validProblem(p *Problem) bool {
	return p == nil || problemCode.MatchString(p.Code) && sitefiles.ValidDetail(p.Detail)
}

func (s Site) valid() bool {
	if s.Since.IsZero() || s.User != User || !passwordText.MatchString(s.Password) || !validProblem(s.Problem) {
		return false
	}
	if s.URL != "" && !sitefiles.ValidGitSource(sitefiles.GitSource{URL: s.URL, Branch: "main", Folder: s.Folder, Into: s.Into}) {
		return false
	}
	for branch, was := range s.Ended {
		if was.Number < 1 || !sitefiles.GitBranch(branch) || !commitID.MatchString(was.Commit) || was.Why != RemovingAge && was.Why != EndedByHand {
			return false
		}
	}
	for _, p := range s.Previews {
		if p.Number < 1 || !sitefiles.GitBranch(p.Branch) || !userName.MatchString(p.Username) || !previewName.MatchString(p.Domain) ||
			(p.AccountID != "" && !accountID.MatchString(p.AccountID)) || !commitID.MatchString(p.Commit) ||
			(p.Live != "" && !commitID.MatchString(p.Live)) || p.Missed < 0 || !validProblem(p.Problem) {
			return false
		}
	}
	return true
}

func (r *Runner) path() string { return filepath.Join(r.dir, fileName) }

func (r *Runner) read() (map[string]Site, error) {
	path := r.path()
	if err := securestate.CheckPath(path); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnreadable, err)
	}
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnreadable, err)
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, maxFileBytes+1))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnreadable, err)
	}
	if len(raw) > maxFileBytes {
		return nil, fmt.Errorf("%w: larger than %d bytes", ErrUnreadable, maxFileBytes)
	}
	var v file
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(&v); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnreadable, err)
	}
	if d.More() || v.Version != 1 {
		return nil, fmt.Errorf("%w: version %d", ErrUnreadable, v.Version)
	}
	for id, s := range v.Websites {
		if !accountID.MatchString(id) || !s.valid() {
			return nil, fmt.Errorf("%w: the entry of %q is not one the panel writes", ErrUnreadable, id)
		}
	}
	return v.Websites, nil
}

// write replaces the file atomically: a new 0600 file in the same folder,
// synced, then renamed over the old one, as internal/gitauto does.
func (r *Runner) write() error {
	v := file{Version: 1, Websites: make(map[string]Site, len(r.sites))}
	for id, e := range r.sites {
		s := e.Site
		for _, p := range e.previews {
			s.Previews = append(s.Previews, p.Preview)
		}
		v.Websites[id] = s
	}
	raw, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	path := r.path()
	if err := securestate.CheckPath(path); err != nil {
		return err
	}
	tmp := path + ".tmp-" + token(8)
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	err = f.Chmod(0600)
	if err == nil {
		_, err = f.Write(append(raw, '\n'))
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
	syncDir(r.dir)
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

// token is n random bytes in hex. crypto/rand.Read never fails.
func token(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// newPassword is 20 letters and digits, about 100 bits, without the ones
// people take for another.
func newPassword() string {
	const letters = "abcdefghijkmnpqrstuvwxyz23456789"
	b := make([]byte, 20)
	_, _ = rand.Read(b)
	for i := range b {
		b[i] = letters[int(b[i])%len(letters)]
	}
	return string(b)
}
