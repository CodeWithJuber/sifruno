// Package plans keeps the host's named plans: the disk, process, memory,
// CPU and disk-speed limits a website can be given under one name, such as
// "Starter", the tools of the panel its customers can use, and how many
// mailboxes, databases and domains they can have. The panel
// keeps them in one private JSON file; the root broker has no part in it. A
// website is on a plan when its hosting account's Plan text names it. The
// limits are copied onto the account when an admin puts it on the plan, so
// changing a plan's limits changes no website by itself. The tools and the
// numbers are read from the plan on each request, so changing those reaches
// every website on it at once.
package plans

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
	"runtime"
	"slices"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"sifruno/internal/securestate"
)

const (
	// MaxPlans bounds the list, MaxName a plan's name in bytes (the broker
	// takes a plan text of at most 64).
	MaxPlans = 50
	MaxName  = 64
	// MaxFormerNames bounds the names a plan was renamed from, which its
	// websites may still carry; maxEarlier the earlier limits kept to tell
	// a website that has the old limits from one changed by hand.
	MaxFormerNames = 20
	maxEarlier     = 20

	fileName     = "plans.json"
	maxFileBytes = 512 << 10
)

// The bounds of a plan's limits: the broker's own for processes, memory,
// CPU and disk speed (internal/hostaccounts/limits.go; a test there keeps
// the two the same), and for disk those a new website takes.
const (
	MinDiskMiB    = 1024
	MaxDiskMiB    = 1 << 20
	MinProcesses  = 32
	MaxProcesses  = 4096
	MinMemoryMiB  = 256
	MaxMemoryMiB  = 65536
	MinCPUPercent = 10
	MaxCPUPercent = 6400
	MinIOMiB      = 1
	MaxIOMiB      = 10240
	MinIOPS       = 100
	MaxIOPS       = 1000000
)

// Limits are what a plan gives a website. In a website's limits as they are
// now, a zero is a limit the server did not report.
type Limits struct {
	DiskMiB        int `json:"disk_mib"`
	Processes      int `json:"processes"`
	MemoryMiB      int `json:"memory_mib"`
	CPUPercent     int `json:"cpu_percent"`
	IOMiBPerSecond int `json:"io_mib_per_second"`
	IOPS           int `json:"iops"`
}

// The tools of a website's panel a plan can be without. They are about what
// a customer's login may do in the panel: what a customer already set up (a
// scheduled job, a mailbox, a key for SFTP) keeps working.
const (
	ToolFiles     = "files" // the file manager and the keys for SFTP
	ToolGit       = "git"
	ToolBackups   = "backups"   // restoring and downloading; the host's backups go on
	ToolDomains   = "domains"   // more domains, redirects, protected folders and blocked addresses
	ToolDNS       = "dns"       // changing the records of its zone
	ToolEmail     = "email"     // mailboxes and forwarders
	ToolDatabases = "databases" // phpMyAdmin included
	ToolCron      = "cron"
	ToolLogs      = "logs"
	ToolWordPress = "wordpress" // opening WordPress admin without its password

	ToolWordPressUpdates = "wordpress_updates" // checking for them and installing them
)

// Tools are all of them, in the order the panel lists them.
var Tools = []string{ToolFiles, ToolGit, ToolBackups, ToolDomains, ToolDNS, ToolEmail, ToolDatabases, ToolCron, ToolLogs, ToolWordPress, ToolWordPressUpdates}

// MaxCount is the most a plan can name of one thing. The server has limits of
// its own, which hold either way.
const MaxCount = 1000

// MaxTrafficGiB is the most traffic a month a plan can name: 1 PB.
const MaxTrafficGiB = 1 << 20

// Counts are how many of a thing the customers of one website can have before
// they can add no more. 0 is no number: only the server's own limit holds. To
// leave a plan without any, its tool is taken off. They stop an addition and
// nothing else: a website that has more keeps what it has.
//
// TrafficGiB is how much one website is meant to serve in a month. It stops
// nothing: the panel shows it beside what was served and tells the admins
// (internal/alerts).
type Counts struct {
	Mailboxes int `json:"mailboxes,omitempty"`
	Databases int `json:"databases,omitempty"`
	Domains   int `json:"domains,omitempty"` // beside the website's main domain

	TrafficGiB int `json:"traffic_gib,omitempty"`
}

// CountsChange is what a save says about them: nil leaves a number as it is.
type CountsChange struct{ Mailboxes, Databases, Domains, TrafficGiB *int }

// On is c after the change.
func (n CountsChange) On(c Counts) Counts {
	for _, v := range []struct{ to, from *int }{{&c.Mailboxes, n.Mailboxes}, {&c.Databases, n.Databases}, {&c.Domains, n.Domains}, {&c.TrafficGiB, n.TrafficGiB}} {
		if v.from != nil {
			*v.to = *v.from
		}
	}
	return c
}

// ValidateCounts checks each number is 0 or inside its bounds.
func ValidateCounts(c Counts) error {
	for _, f := range []struct {
		field      string
		value, max int
	}{{"max_mailboxes", c.Mailboxes, MaxCount}, {"max_databases", c.Databases, MaxCount}, {"max_domains", c.Domains, MaxCount}, {"traffic_gib", c.TrafficGiB, MaxTrafficGiB}} {
		if f.value < 0 || f.value > f.max {
			return &FieldError{f.field, fmt.Sprintf("must be a whole number from 1 to %d, or 0 for no limit of the plan's own.", f.max)}
		}
	}
	return nil
}

// Plan is one named plan. ID never changes.
type Plan struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Limits Limits `json:"limits"`
	// ToolsOff are the tools the customers of its websites cannot use, in
	// Tools' order. It names what is off, so a tool a later version brings is
	// there on every plan until an admin takes it off.
	ToolsOff []string `json:"tools_off,omitempty"`
	// Most is how many of a thing the customers of one of its websites can
	// have, and its traffic a month.
	Most Counts `json:"most,omitzero"`
	// FormerNames are names it had before; a website that still carries one
	// is still on this plan, and no other plan may take it.
	FormerNames []string `json:"former_names,omitempty"`
	// Earlier are limits it had before, newest first.
	Earlier []Limits `json:"earlier_limits,omitempty"`
}

// Saved is the list as stored, with the revision a change must name.
// Revision 0 is a list that was never saved.
type Saved struct {
	Revision uint64
	Plans    []Plan
}

type file struct {
	Version  int    `json:"version"`
	Revision uint64 `json:"revision"`
	Plans    []Plan `json:"plans"`
}

// FieldError is a value a plan cannot hold, and why, in words a person
// reads after the field's label.
type FieldError struct {
	Field  string // name, disk_mib, processes, memory_mib, cpu_percent, io_mib_per_second, iops, tools_off, max_mailboxes, max_databases, max_domains or traffic_gib
	Reason string
}

func (e *FieldError) Error() string { return e.Field + " " + e.Reason }

var (
	// ErrStale: the list was saved after the revision the change named.
	ErrStale = errors.New("plans: the list changed since it was read")
	// ErrNotFound: no plan has that ID.
	ErrNotFound = errors.New("plans: no such plan")
	// ErrFull: the list holds MaxPlans, or the plan MaxFormerNames.
	ErrFull = errors.New("plans: no room left")
	// ErrUnreadable: the file is there but is not one this package wrote.
	// It is never read as an empty list, and a change does not replace it.
	ErrUnreadable = errors.New("plans: the saved plans could not be read")
)

var idLength = 32

// ValidateName checks a plan's name. "default" is what a hosting account
// without a plan carries, and "Custom" is what the panel calls a website on
// no plan, so neither can name one.
func ValidateName(name string) error {
	bad := func(why string) error { return &FieldError{"name", why} }
	switch {
	case name == "":
		return bad("is empty.")
	case !utf8.ValidString(name):
		return bad("is not valid text.")
	case strings.ContainsFunc(name, func(r rune) bool {
		return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || r == '\u2028' || r == '\u2029'
	}):
		return bad("has a hidden character, such as a line break or a direction mark.")
	case strings.TrimSpace(name) != name:
		return bad("starts or ends with a space.")
	case len(name) > MaxName:
		return bad(fmt.Sprintf("is longer than %d bytes.", MaxName))
	case strings.EqualFold(name, "default") || strings.EqualFold(name, "custom"):
		return bad("is a word the panel uses for a website without a plan. Choose another.")
	case isID(name):
		return bad("looks like an ID. Choose a name.")
	}
	return nil
}

// SizeText is a size in MiB in the words the panel shows a person: "5 GB",
// and "1844 MB" where it is not a whole number of GB (1024 MB to a GB, as
// hosting plans count).
func SizeText[N int | uint32 | int64](mib N) string {
	if mib >= 1024 && mib%1024 == 0 {
		return fmt.Sprintf("%d GB", mib/1024)
	}
	return fmt.Sprintf("%d MB", mib)
}

// ValidateLimits checks every limit is inside its bounds.
func ValidateLimits(l Limits) error {
	for _, f := range []struct {
		field           string
		value, min, max int
	}{
		{"disk_mib", l.DiskMiB, MinDiskMiB, MaxDiskMiB},
		{"processes", l.Processes, MinProcesses, MaxProcesses},
		{"memory_mib", l.MemoryMiB, MinMemoryMiB, MaxMemoryMiB},
		{"cpu_percent", l.CPUPercent, MinCPUPercent, MaxCPUPercent},
		{"io_mib_per_second", l.IOMiBPerSecond, MinIOMiB, MaxIOMiB},
		{"iops", l.IOPS, MinIOPS, MaxIOPS},
	} {
		if f.value < f.min || f.value > f.max {
			return &FieldError{f.field, fmt.Sprintf("must be a whole number from %d to %d.", f.min, f.max)}
		}
	}
	return nil
}

// cleanTools is off in Tools' order, each once, or nil for none. A word that
// names no tool is an error: ignoring it would leave on what the admin took
// off.
func cleanTools(off []string) ([]string, error) {
	for _, tool := range off {
		if !slices.Contains(Tools, tool) {
			return nil, &FieldError{"tools_off", fmt.Sprintf("names %q, which is no tool of this panel.", tool)}
		}
	}
	var out []string
	for _, tool := range Tools {
		if slices.Contains(off, tool) {
			out = append(out, tool)
		}
	}
	return out, nil
}

// Without reports whether the customers of the plan's websites cannot use
// the tool.
func (p Plan) Without(tool string) bool { return slices.Contains(p.ToolsOff, tool) }

func isID(s string) bool {
	if len(s) != idLength {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil && s == strings.ToLower(s)
}

// Names reports whether text, as a hosting account's Plan carries it, names
// this plan: its name or one it had, whatever the case.
func (p Plan) Names(text string) bool {
	if strings.EqualFold(p.Name, text) {
		return true
	}
	return slices.ContainsFunc(p.FormerNames, func(n string) bool { return strings.EqualFold(n, text) })
}

// Named is the plan text names, if any. No two plans share a name.
func Named(list []Plan, text string) (Plan, bool) {
	for _, p := range list {
		if p.Names(text) {
			return p, true
		}
	}
	return Plan{}, false
}

// Find is the plan with this ID, else the plan with this name.
func Find(list []Plan, ref string) (Plan, bool) {
	for _, p := range list {
		if p.ID == ref {
			return p, true
		}
	}
	return Named(list, ref)
}

// Standing says how a website's limits relate to its plan's.
type Standing string

const (
	// Same: they are the plan's.
	Same Standing = "same"
	// Earlier: they differ only by what the plan was before: the plan
	// changed, and the website has not been given the new limits.
	Earlier Standing = "earlier"
	// Own: at least one is neither the plan's nor one it had: changed on the
	// website itself (or before it was on this plan).
	Own Standing = "own"
)

// speedless is l without the disk-speed limits, for a server that does not
// report them.
func speedless(l Limits) Limits {
	l.IOMiBPerSecond, l.IOPS = 0, 0
	return l
}

// Compare reads a website's standing from what it has now. The disk limit
// and the other limits are two changes, so each is compared on its own: a
// change that reached only one of them still reads as the old limits. Disk
// speed the server does not report is left out.
func (p Plan) Compare(now Limits) Standing {
	disk := func(l Limits) int { return l.DiskMiB }
	rest := func(l Limits) Limits {
		l.DiskMiB = 0
		if now.IOMiBPerSecond == 0 && now.IOPS == 0 {
			l = speedless(l)
		}
		return l
	}
	diskSame, restSame := disk(now) == disk(p.Limits), rest(now) == rest(p.Limits)
	if diskSame && restSame {
		return Same
	}
	diskOld := diskSame || slices.ContainsFunc(p.Earlier, func(l Limits) bool { return disk(l) == disk(now) })
	restOld := restSame || slices.ContainsFunc(p.Earlier, func(l Limits) bool { return rest(l) == rest(now) })
	if diskOld && restOld {
		return Earlier
	}
	return Own
}

// Store keeps the list in one file in a private folder. One Store per
// folder: its mutex orders reads and saves within the panel.
type Store struct {
	dir string
	mu  sync.Mutex
}

// Open makes or opens the store's private folder (0700). The list is read
// on each use, so a file that cannot be read does not stop the panel.
func Open(dir string) (*Store, error) {
	dir, err := securestate.Dir(dir)
	if err != nil {
		return nil, err
	}
	return &Store{dir: dir}, nil
}

// Path is the file, for an admin's Technical details.
func (s *Store) Path() string { return filepath.Join(s.dir, fileName) }

// Read returns the saved list; a missing file is an empty one at revision 0.
func (s *Store) Read() (Saved, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.read()
}

// Create adds a plan to the list at revision expected. toolsOff are the tools
// its customers cannot use, most how many of a thing they can have.
func (s *Store) Create(name string, limits Limits, toolsOff []string, most Counts, expected uint64) (Plan, Saved, error) {
	toolsOff, err := cleanTools(toolsOff)
	if err != nil {
		return Plan{}, Saved{}, err
	}
	raw := make([]byte, idLength/2)
	if _, err := rand.Read(raw); err != nil {
		return Plan{}, Saved{}, err
	}
	p := Plan{ID: hex.EncodeToString(raw), Name: name, Limits: limits, ToolsOff: toolsOff, Most: most}
	saved, err := s.change(expected, func(list []Plan) ([]Plan, error) {
		if len(list) >= MaxPlans {
			return nil, ErrFull
		}
		if err := check(list, p); err != nil {
			return nil, err
		}
		return append(list, p), nil
	})
	return p, saved, err
}

// Update renames a plan and sets its limits. The old name and limits are
// kept, so the websites on it stay on it and read as having the old limits.
// toolsOff replaces the tools its customers cannot use, and most how many of
// a thing they can have; what is nil stays as it is.
func (s *Store) Update(id, name string, limits Limits, toolsOff *[]string, most CountsChange, expected uint64) (Plan, Saved, error) {
	var out Plan
	var tools []string
	if toolsOff != nil {
		clean, err := cleanTools(*toolsOff)
		if err != nil {
			return Plan{}, Saved{}, err
		}
		tools = clean
	}
	saved, err := s.change(expected, func(list []Plan) ([]Plan, error) {
		i := slices.IndexFunc(list, func(p Plan) bool { return p.ID == id })
		if i < 0 {
			return nil, ErrNotFound
		}
		p := list[i]
		if p.Name != name {
			former := slices.DeleteFunc(slices.Clone(p.FormerNames), func(n string) bool { return strings.EqualFold(n, name) })
			if !strings.EqualFold(p.Name, name) {
				former = append(former, p.Name)
			}
			if len(former) > MaxFormerNames {
				return nil, ErrFull
			}
			p.FormerNames, p.Name = former, name
		}
		if p.Limits != limits {
			earlier := append([]Limits{p.Limits}, slices.DeleteFunc(slices.Clone(p.Earlier), func(l Limits) bool { return l == limits || l == p.Limits })...)
			p.Earlier, p.Limits = earlier[:min(len(earlier), maxEarlier)], limits
		}
		if toolsOff != nil {
			p.ToolsOff = tools
		}
		p.Most = most.On(p.Most)
		if err := check(list, p); err != nil {
			return nil, err
		}
		list[i], out = p, p
		return list, nil
	})
	return out, saved, err
}

// Delete removes a plan. Whether any website is on it is the caller's to
// check: the store knows none.
func (s *Store) Delete(id string, expected uint64) (Saved, error) {
	return s.change(expected, func(list []Plan) ([]Plan, error) {
		i := slices.IndexFunc(list, func(p Plan) bool { return p.ID == id })
		if i < 0 {
			return nil, ErrNotFound
		}
		return slices.Delete(list, i, i+1), nil
	})
}

// check is what p must satisfy beside the other plans of list.
func check(list []Plan, p Plan) error {
	if err := ValidateName(p.Name); err != nil {
		return err
	}
	if err := ValidateLimits(p.Limits); err != nil {
		return err
	}
	if err := ValidateCounts(p.Most); err != nil {
		return err
	}
	for _, other := range list {
		if other.ID != p.ID && other.Names(p.Name) {
			why := "is taken: another plan is called " + other.Name + "."
			if !strings.EqualFold(other.Name, p.Name) {
				why = "is taken: the plan " + other.Name + " was called that before, and websites may still carry it."
			}
			return &FieldError{"name", why}
		}
	}
	return nil
}

func (s *Store) change(expected uint64, apply func([]Plan) ([]Plan, error)) (Saved, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	current, err := s.read()
	if err != nil {
		return Saved{}, err
	}
	if current.Revision != expected {
		return current, ErrStale
	}
	list, err := apply(slices.Clone(current.Plans))
	if err != nil {
		return current, err
	}
	next := Saved{Revision: current.Revision + 1, Plans: list}
	raw, err := json.MarshalIndent(file{Version: 1, Revision: next.Revision, Plans: list}, "", "  ")
	if err != nil {
		return current, err
	}
	if len(raw) >= maxFileBytes {
		return current, ErrFull
	}
	if err := s.write(append(raw, '\n')); err != nil {
		return current, err
	}
	return next, nil
}

func (s *Store) read() (Saved, error) {
	path := s.Path()
	if err := securestate.CheckPath(path); err != nil {
		return Saved{}, fmt.Errorf("%w: %v", ErrUnreadable, err)
	}
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return Saved{Plans: []Plan{}}, nil
	}
	if err != nil {
		return Saved{}, fmt.Errorf("%w: %v", ErrUnreadable, err)
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, maxFileBytes+1))
	if err != nil {
		return Saved{}, fmt.Errorf("%w: %v", ErrUnreadable, err)
	}
	if len(raw) > maxFileBytes {
		return Saved{}, fmt.Errorf("%w: larger than %d bytes", ErrUnreadable, maxFileBytes)
	}
	var v file
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(&v); err != nil {
		return Saved{}, fmt.Errorf("%w: %v", ErrUnreadable, err)
	}
	if d.More() {
		return Saved{}, fmt.Errorf("%w: more than one JSON value", ErrUnreadable)
	}
	if v.Version != 1 || v.Revision == 0 || len(v.Plans) > MaxPlans {
		return Saved{}, fmt.Errorf("%w: version %d, revision %d, %d plans", ErrUnreadable, v.Version, v.Revision, len(v.Plans))
	}
	ids := map[string]bool{}
	for i, p := range v.Plans {
		if !isID(p.ID) || ids[p.ID] || len(p.FormerNames) > MaxFormerNames || len(p.Earlier) > maxEarlier {
			return Saved{}, fmt.Errorf("%w: plan %d", ErrUnreadable, i+1)
		}
		ids[p.ID] = true
		if tools, err := cleanTools(p.ToolsOff); err != nil || !slices.Equal(tools, p.ToolsOff) {
			return Saved{}, fmt.Errorf("%w: plan %d: tools %q", ErrUnreadable, i+1, p.ToolsOff)
		}
		if err := check(v.Plans[:i], p); err != nil {
			return Saved{}, fmt.Errorf("%w: plan %d: %v", ErrUnreadable, i+1, err)
		}
	}
	if v.Plans == nil {
		v.Plans = []Plan{}
	}
	return Saved{Revision: v.Revision, Plans: v.Plans}, nil
}

// write replaces the file atomically: a new 0600 file in the same folder,
// synced, then renamed over the old one.
func (s *Store) write(raw []byte) error {
	path := s.Path()
	if err := securestate.CheckPath(path); err != nil {
		return err
	}
	f, err := os.CreateTemp(s.dir, fileName+".tmp-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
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
		if d, err := os.Open(s.dir); err == nil {
			_ = d.Sync()
			_ = d.Close()
		}
	}
	return nil
}
