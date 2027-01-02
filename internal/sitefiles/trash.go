package sitefiles

import (
	"regexp"
	"strings"
	"time"
)

// A website's trash is the folder TrashFolder in its home, outside every
// folder the web server serves, private to the website's user (0700). Each
// thing moved there gets a folder of its own, named for the time it was
// moved and a random word, which holds the thing itself (data, renamed, so
// it keeps its bytes and permissions) and where it was (info.json). What is
// in the trash counts against the website's disk quota.
//
// The website's user can write all of it over SFTP or PHP, so nothing found
// there is trusted: only names of that form are items, info.json is read
// bounded and checked, no link is followed, and every operation reads at
// most trashScanNames names and removes for a bounded time.
//
// Items older than TrashKeepDays are removed when the file manager works on
// the website: a request with Sweep set, which the broker sets on a list, a
// trash, a delete and a list of the trash of a website that may be changed.
// Nothing else removes them.

const (
	// OpTrash moves the file or folder at Path into the trash.
	OpTrash = "trash"
	// OpTrashList lists what is in the trash.
	OpTrashList = "trash_list"
	// OpTrashRestore puts the item Item back where it was, never over a
	// name that is there, making missing parent folders.
	OpTrashRestore = "trash_restore"
	// OpTrashPurge removes the item Item for good; OpTrashEmpty everything
	// in the trash.
	OpTrashPurge = "trash_purge"
	OpTrashEmpty = "trash_empty"
)

const (
	TrashFolder   = ".sifruno-trash"
	TrashKeepDays = 30
	// MaxTrashItems is how many items the trash holds; a move past it is
	// refused, and the list shows no more.
	MaxTrashItems = 1000

	trashKeep = TrashKeepDays * 24 * time.Hour
	// trashData and trashInfo are the names in an item's folder.
	trashData    = "data"
	trashInfo    = "info.json"
	maxTrashInfo = 8 << 10
	// maxTrashSize is the largest whole number a browser reads exactly; one
	// item over it would keep the panel from showing the whole list.
	maxTrashSize = 1<<53 - 1
)

// TrashItem is one thing in the trash. Path is where it was, relative to
// the home; Type as an Entry's. Size is the bytes of the file, or of the
// files in the folder; Partial says the folder was too large to add up, so
// it holds at least that. Deleted is when it was moved, RFC 3339 in UTC.
type TrashItem struct {
	ID      string `json:"id"`
	Path    string `json:"path"`
	Type    string `json:"type"`
	Size    int64  `json:"size"`
	Partial bool   `json:"partial,omitempty"`
	Deleted string `json:"deleted"`
}

// TrashAnswer is what an operation on the trash answers. A list fills
// Items (newest first), Skipped (names in the trash that are not items it
// can read) and Truncated (more items than are listed). A restore fills
// Items with the one put back. Left is what a purge or an empty did not
// remove: it ran out of time, or the website's permissions kept it.
type TrashAnswer struct {
	Items     []TrashItem `json:"items,omitempty"`
	Skipped   int         `json:"skipped,omitempty"`
	Truncated bool        `json:"truncated,omitempty"`
	Left      int         `json:"left,omitempty"`
}

// trashRecord is info.json.
type trashRecord struct {
	Path    string `json:"path"`
	Type    string `json:"type"`
	Size    int64  `json:"size"`
	Partial bool   `json:"partial,omitempty"`
}

var trashIDPattern = regexp.MustCompile(`^[0-9]{10}-[0-9a-f]{16}$`)

// TrashID reports whether id has the form of an item's ID.
func TrashID(id string) bool { return trashIDPattern.MatchString(id) }

// InTrash reports whether path, relative to the home, is the trash folder
// or a path inside it.
func InTrash(path string) bool {
	return path == TrashFolder || strings.HasPrefix(path, TrashFolder+"/")
}

// IsTrash reports whether op answers with a TrashAnswer. OpTrash answers
// with the Entry it moved, as a delete does.
func IsTrash(op string) bool {
	return op == OpTrashList || op == OpTrashRestore || op == OpTrashPurge || op == OpTrashEmpty
}

// validSweep reports whether a request of op may carry Sweep.
func validSweep(op string) bool {
	return op == OpList || op == OpDelete || op == OpTrash || op == OpTrashList
}

// originalPath reports whether an item may have been at path: a usable
// path, not the home, not in the trash and not in the locked folder.
func originalPath(path string) bool {
	names, ok := SplitPath(path)
	return ok && len(names) > 0 && !InTrash(path) && !Locked(path)
}

func validTrashItem(i TrashItem) bool {
	t, err := time.Parse(time.RFC3339, i.Deleted)
	return TrashID(i.ID) && originalPath(i.Path) && validType(i.Type) && i.Size >= 0 && i.Size <= maxTrashSize &&
		err == nil && t.UTC().Format(time.RFC3339) == i.Deleted
}

func validType(t string) bool { return t == "file" || t == "folder" || t == "link" || t == "other" }

// validTrashAnswer checks the shape each operation on the trash answers.
func validTrashAnswer(r Request, a TrashAnswer) bool {
	if len(a.Items) > MaxTrashItems || a.Skipped < 0 || a.Skipped > 1<<30 || a.Left < 0 || a.Left > 1<<30 {
		return false
	}
	seen := map[string]bool{}
	for _, i := range a.Items {
		if !validTrashItem(i) || seen[i.ID] {
			return false
		}
		seen[i.ID] = true
	}
	switch r.Op {
	case OpTrashList:
		return a.Left == 0
	case OpTrashRestore:
		return len(a.Items) == 1 && a.Items[0].ID == r.Item && a.Skipped == 0 && !a.Truncated && a.Left == 0
	}
	return a.Items == nil && a.Skipped == 0 && !a.Truncated
}
