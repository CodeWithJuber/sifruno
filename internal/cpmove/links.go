package cpmove

import (
	"context"
	"sort"
	"strings"
)

// The home's links. A Home is a small model of a website's home, by
// home-relative name, so that once every entry is in it each link can be
// followed as the kernel will once the home is copied: one part at a time
// from the link's folder, each link on the way replaced by its text, ".."
// taken from where the path really is, the home as the root. A link's text
// alone can look inside the home and still lead out of it (a ".." after a
// link to the home itself), so a caller judges links by Links, not by their
// text. Read builds one from a backup file's entries; a caller builds one
// from another listing of a home with Add (the WHM and SSH moves list the
// old server's home, and the copy they stage), so every Source's links are
// followed by this one code. The model's keys share the bytes of the names
// it is given.

// LinkProblem says why a link leads nowhere a copy of the home can keep.
type LinkProblem string

const (
	// LinkOutside: the link, or one on its way, is absolute, climbs out of
	// the home, or has a form Read never makes (a backslash, a drive).
	LinkOutside LinkProblem = "outside"
	// LinkLoop: following it meets more than maxLinkHops links, which the
	// kernel refuses (ELOOP).
	LinkLoop LinkProblem = "loop"
	// LinkMissing: it leads to a name the home does not hold, to a part
	// Read leaves out (homeExcludes: mail, logs, tmp and the rest), or on
	// through a file.
	LinkMissing LinkProblem = "missing"
)

// Link is one link in the website's home and where it leads.
type Link struct {
	// Name is the link's home-relative name; Target its text as the
	// archive holds it.
	Name, Target string
	// To is where it leads, home-relative ("." is the home itself), when
	// Problem is empty.
	To string
	// Folder says To is a folder.
	Folder bool
	// Holds says that folder holds a .htaccess file or a link to a folder
	// somewhere below it.
	Holds   bool
	Problem LinkProblem
}

// LinkError is an archive whose home holds an entry below one of its own
// links. A tar made from real folders never does, and writing the entry
// would follow the link, so Read stops before the sink sees it. Both names
// are home-relative; Entry is empty when the entries came first and the
// link of the same name after them. It is an ErrArchive.
type LinkError struct {
	Link, Entry string
}

func (e *LinkError) Error() string {
	if e.Entry == "" {
		return "cpmove: the archive makes " + e.Link + " a link after entries inside it"
	}
	return "cpmove: the archive holds " + e.Entry + " below its own link " + e.Link
}

func (e *LinkError) Unwrap() error { return ErrArchive }

// HardLinkError is an archive that holds a .htaccess file in force for the
// website as a second name (hard link) of another file. Read makes no such
// name, so the folder the rules protect would arrive open: it stops instead.
// Name is home-relative. It is an ErrArchive.
type HardLinkError struct{ Name string }

func (e *HardLinkError) Error() string {
	return "cpmove: the archive holds " + e.Name + " as a hard link"
}

func (e *HardLinkError) Unwrap() error { return ErrArchive }

// What the model records for each home entry: its kind, and marks.
const (
	kindDir uint8 = 1 + iota
	kindFile
	kindLink
	kindMask uint8 = 0x0f
	// markImplied is a folder the archive does not list, which the sink
	// makes for an entry below it.
	markImplied uint8 = 0x10
	// markHtaccess and markFolderLink: a .htaccess, or a link that leads
	// to a folder, lies somewhere below this folder.
	markHtaccess   uint8 = 0x20
	markFolderLink uint8 = 0x40
	// markUnmade is a link Read does not make, because its text climbs out
	// of the home or has a form it never makes: the copy will not hold it.
	markUnmade uint8 = 0x80
)

// maxLinkHops is the kernel's limit on links in one path (MAXSYMLINKS).
const maxLinkHops = 40

// splitCost is what one part of a name or a link's text costs when the
// model splits or walks it: the part's own string header and call, which
// outweigh a 1-byte part.
const splitCost = 16

// Home is the model of one home. It is bounded: at most maxNames names,
// counting the folders it implies above an entry, and maxCost units of
// work for placing every name and following every link together. A unit
// is a byte of a name the model looks at or builds, and splitCost for each
// part it splits off; past either bound Add, Links and Read stop with
// ErrLimit, so a hostile listing costs a bounded memory and time.
type Home struct {
	model    map[string]uint8
	linkText map[string]string
	maxNames int
	cost     int
	maxCost  int
}

// NewHome is an empty model of a home, with the bounds above.
func NewHome(maxNames, maxCost int) *Home {
	return &Home{model: map[string]uint8{".": kindDir}, linkText: map[string]string{}, maxNames: maxNames, maxCost: maxCost}
}

// EntryKind is what a home entry is, for Add.
type EntryKind uint8

const (
	EntryFolder = EntryKind(kindDir)
	EntryFile   = EntryKind(kindFile)
	EntryLink   = EntryKind(kindLink)
)

// Add records one entry of the home by its clean home-relative name (no
// empty, "." or ".." part, never the home itself), with a link's text as
// the link holds it. A folder may come after the entries inside it; an
// entry it holds may not come after a link of the same name. A name that
// is not clean or repeats, or an entry below a file, is ErrArchive; an
// entry below a link is a *LinkError; past the bounds, ErrLimit. A link
// whose text leaves the home is kept all the same: Links says so.
func (h *Home) Add(name string, kind EntryKind, target string) error {
	_, err := h.Make(name, kind, target)
	return err
}

// Make is Add for a reader that also writes the entry: made says a link's
// text stays inside the home, so a copy may make it. A reader makes no
// other link.
func (h *Home) Make(name string, kind EntryKind, target string) (made bool, err error) {
	if err := h.charge(nameCost(name)); err != nil {
		return false, err
	}
	if clean, ok := canonicalName(name, false); !ok || clean != name || kind < EntryFolder || kind > EntryLink {
		return false, ErrArchive
	}
	return h.add(name, uint8(kind), target)
}

// charge counts n units of work; past the budget it is ErrLimit.
func (h *Home) charge(n int) error {
	if h.cost += n; h.cost > h.maxCost {
		return ErrLimit
	}
	return nil
}

// NameCost is what looking at a name part by part costs, for a reader that
// bounds the names it skips.
func NameCost(name string) int { return nameCost(name) }

// nameCost is what looking at a name part by part costs.
func nameCost(name string) int {
	return len(name) + splitCost*(strings.Count(name, "/")+1)
}

// split splits a link's text into its parts and charges them.
func (h *Home) split(text string) ([]string, error) {
	if err := h.charge(nameCost(text)); err != nil {
		return nil, err
	}
	return strings.Split(text, "/"), nil
}

// parent is the folder a clean home-relative name is in: "." for the home.
// It slices the name, so it builds nothing.
func parent(name string) string {
	if i := strings.LastIndexByte(name, '/'); i >= 0 {
		return name[:i]
	}
	return "."
}

// add records one entry of the home, whose name Read has checked and
// charged, and keeps a link's text. made says the link's text stays inside
// the home, so a copy may make it; Read makes no other link.
func (h *Home) add(rel string, kind uint8, target string) (made bool, err error) {
	if err := h.place(rel, kind); err != nil {
		return false, err
	}
	if kind != kindLink {
		return false, nil
	}
	h.linkText[rel] = target
	// linkTarget joins the link's folder and its text, then cleans that.
	if err := h.charge(2 * (len(rel) + len(target))); err != nil {
		return false, err
	}
	if _, inside := linkTarget(rel, target, false); !inside {
		// Never made; Links names it, and the caller decides.
		h.model[rel] |= markUnmade
		return false, nil
	}
	return true, nil
}

// place records a home entry (never the home itself). An entry below a link
// stops the read; folders above an entry that were not listed are recorded
// as the folders the sink makes. The model holds at most maxNames names, so
// deep names with unlisted folders cost a bounded memory, and each folder
// it climbs through is charged, so they cost a bounded time.
func (h *Home) place(rel string, kind uint8) error {
	if len(h.model) >= h.maxNames {
		return ErrLimit
	}
	for p := parent(rel); p != "."; p = parent(p) {
		if err := h.charge(len(p) + splitCost); err != nil {
			return err
		}
		k, ok := h.model[p]
		if !ok {
			if len(h.model) >= h.maxNames {
				return ErrLimit
			}
			h.model[p] = kindDir | markImplied
			continue
		}
		switch k & kindMask {
		case kindLink:
			return &LinkError{Link: p, Entry: rel}
		case kindFile:
			return ErrArchive
		}
		// A folder already placed had the folders above it checked.
		break
	}
	if err := h.charge(len(rel)); err != nil {
		return err
	}
	if k, ok := h.model[rel]; ok {
		// Read refuses a repeated name, so this is a folder the entries
		// before it needed: the archive may list it now, as a folder.
		switch {
		case kind == kindLink:
			return &LinkError{Link: rel}
		case k&markImplied == 0 || kind != kindDir:
			return ErrArchive
		}
		h.model[rel] = k &^ markImplied
		return nil
	}
	h.model[rel] = kind
	if rel == ".htaccess" || strings.HasSuffix(rel, "/.htaccess") {
		return h.mark(rel, markHtaccess)
	}
	return nil
}

// mark sets m on every folder above rel, the home included. A folder that
// has it already has folders above it that have it too.
func (h *Home) mark(rel string, m uint8) error {
	for p := rel; p != "."; {
		p = parent(p)
		if err := h.charge(len(p) + splitCost); err != nil {
			return err
		}
		if h.model[p]&m != 0 {
			return nil
		}
		h.model[p] |= m
	}
	return nil
}

// Links follows every link of the home, in name order, then says of each
// link to a folder whether that folder holds a .htaccess or a link to a
// folder below it.
func (h *Home) Links(ctx context.Context) ([]Link, error) {
	names := make([]string, 0, len(h.linkText))
	for n := range h.linkText {
		names = append(names, n)
	}
	sort.Strings(names)
	out := make([]Link, len(names))
	for i, n := range names {
		if ctx.Err() != nil {
			return nil, ErrCanceled
		}
		l, err := h.follow(n)
		if err != nil {
			return nil, err
		}
		if l.Folder {
			if err := h.mark(n, markFolderLink); err != nil {
				return nil, err
			}
		}
		out[i] = l
	}
	for i := range out {
		if out[i].Folder {
			out[i].Holds = h.model[out[i].To]&(markHtaccess|markFolderLink) != 0
		}
	}
	return out, nil
}

// follow resolves the link name among the model's entries, charging each
// text split and the bytes of each name looked up or folder climbed out of.
// The parts still to follow are a stack with the innermost link's text on
// top, so following a link costs its own text, never a copy of what is
// left.
func (h *Home) follow(name string) (Link, error) {
	l := Link{Name: name, Target: h.linkText[name]}
	if h.model[name]&markUnmade != 0 {
		l.Problem = LinkOutside
		return l, nil
	}
	at := parent(name)
	if at == "." {
		at = ""
	}
	kind := kindDir
	first, err := h.split(l.Target)
	if err != nil {
		return Link{}, err
	}
	todo := [][]string{first}
	for hops := 1; len(todo) > 0; {
		top := todo[len(todo)-1]
		if len(top) == 0 {
			todo = todo[:len(todo)-1]
			continue
		}
		part := top[0]
		todo[len(todo)-1] = top[1:]
		if err := h.charge(1 + len(at) + len(part)); err != nil {
			return Link{}, err
		}
		if kind == kindFile {
			// Nothing follows a file, not even "/" or ".".
			l.Problem = LinkMissing
			return l, nil
		}
		switch part {
		case "", ".":
			continue
		case "..":
			if at == "" {
				l.Problem = LinkOutside
				return l, nil
			}
			if at = parent(at); at == "." {
				at = ""
			}
			continue
		}
		next := part
		if at != "" {
			next = at + "/" + part
		}
		k, ok := h.model[next]
		switch {
		case !ok:
			l.Problem = LinkMissing
			return l, nil
		case k&kindMask == kindLink:
			if hops++; hops > maxLinkHops {
				l.Problem = LinkLoop
				return l, nil
			}
			if k&markUnmade != 0 {
				l.Problem = LinkOutside
				return l, nil
			}
			parts, err := h.split(h.linkText[next])
			if err != nil {
				return Link{}, err
			}
			todo = append(todo, parts)
		default:
			at, kind = next, k&kindMask
		}
	}
	l.To, l.Folder = at, kind == kindDir
	if at == "" {
		l.To = "."
	}
	return l, nil
}
