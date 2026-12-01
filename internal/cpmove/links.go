package cpmove

import (
	"path"
	"sort"
	"strings"
)

// The home's links. Read keeps a small model of the home it hands the sink,
// by home-relative name, so that once every entry is read it can follow
// each link as the kernel will once the home is copied: one part at a time
// from the link's folder, each link on the way replaced by its text, ".."
// taken from where the path really is, the home as the root. A link's text
// alone can look inside the home and still lead out of it (a ".." after a
// link to the home itself), so a caller judges links by Links, not by their
// text. The model's keys share the bytes of the names Read already keeps.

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

// maxLinkCost bounds the work of following every link together, so a file
// of long chains costs a few seconds at most; past it Read stops with
// ErrLimit. A split costs its text's bytes and splitCost for each part it
// makes (the part's own string header, which outweighs a 1-byte part); a
// lookup costs the name it builds. A home of 100,000 links, each with a
// short text and a folder some 150 bytes deep, costs about 72 million.
const maxLinkCost = 1 << 27

// splitCost is what one part of a split link text costs (linkSplit).
const splitCost = 16

// linkSplit splits a link's text into its parts and charges cost for them.
func linkSplit(text string, cost *int) ([]string, error) {
	parts := strings.Split(text, "/")
	if *cost += len(text) + splitCost*len(parts); *cost > maxLinkCost {
		return nil, ErrLimit
	}
	return parts, nil
}

// place records a home entry (never the home itself) before the sink gets
// it. An entry below a link stops the read; folders above an entry that
// the archive did not list are recorded as the folders the sink makes. The
// model holds at most twice as many names as the archive may hold entries
// (rd.maxModel), so deep names with unlisted folders cost a bounded memory.
func (rd *reader) place(rel string, kind uint8) error {
	if len(rd.model) >= rd.maxModel {
		return ErrLimit
	}
	for p := path.Dir(rel); p != "."; p = path.Dir(p) {
		k, ok := rd.model[p]
		if !ok {
			if len(rd.model) >= rd.maxModel {
				return ErrLimit
			}
			rd.model[p] = kindDir | markImplied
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
	if k, ok := rd.model[rel]; ok {
		// Read refuses a repeated name, so this is a folder the entries
		// before it needed: the archive may list it now, as a folder.
		switch {
		case kind == kindLink:
			return &LinkError{Link: rel}
		case k&markImplied == 0 || kind != kindDir:
			return ErrArchive
		}
		rd.model[rel] = k &^ markImplied
		return nil
	}
	rd.model[rel] = kind
	if path.Base(rel) == ".htaccess" {
		rd.mark(rel, markHtaccess)
	}
	return nil
}

// mark sets m on every folder above rel, the home included. A folder that
// has it already has folders above it that have it too.
func (rd *reader) mark(rel string, m uint8) {
	for p := rel; p != "."; {
		p = path.Dir(p)
		if rd.model[p]&m != 0 {
			return
		}
		rd.model[p] |= m
	}
}

// links follows every link of the home, in name order, then says of each
// link to a folder whether that folder holds a .htaccess or a link to a
// folder below it.
func (rd *reader) links() ([]Link, error) {
	names := make([]string, 0, len(rd.linkText))
	for n := range rd.linkText {
		names = append(names, n)
	}
	sort.Strings(names)
	out := make([]Link, len(names))
	cost := 0
	for i, n := range names {
		if rd.ctx.Err() != nil {
			return nil, ErrCanceled
		}
		l, err := rd.follow(n, &cost)
		if err != nil {
			return nil, err
		}
		if l.Folder {
			rd.mark(n, markFolderLink)
		}
		out[i] = l
	}
	for i := range out {
		if out[i].Folder {
			out[i].Holds = rd.model[out[i].To]&(markHtaccess|markFolderLink) != 0
		}
	}
	return out, nil
}

// follow resolves the link name among the model's entries. cost counts the
// work of every link followed so far: each text split (linkSplit), and the
// bytes of each name looked up or folder climbed out of. The parts still to follow
// are a stack with the innermost link's text on top, so following a link
// costs its own text, never a copy of what is left.
func (rd *reader) follow(name string, cost *int) (Link, error) {
	l := Link{Name: name, Target: rd.linkText[name]}
	if rd.model[name]&markUnmade != 0 {
		l.Problem = LinkOutside
		return l, nil
	}
	at := path.Dir(name)
	if at == "." {
		at = ""
	}
	kind := kindDir
	first, err := linkSplit(l.Target, cost)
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
		if *cost += 1 + len(at) + len(part); *cost > maxLinkCost {
			return Link{}, ErrLimit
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
			if at = path.Dir(at); at == "." {
				at = ""
			}
			continue
		}
		next := part
		if at != "" {
			next = at + "/" + part
		}
		k, ok := rd.model[next]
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
			parts, err := linkSplit(rd.linkText[next], cost)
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
