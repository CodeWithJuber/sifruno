package mailcopy

import (
	"fmt"
	"io"
	"time"

	"sifruno/internal/rsynclist"
)

// This file is for an old mailbox whose files lie on this server, unpacked
// from a backup file: the broker then does what rsync does for one on another
// server, and writes the same listing.

// What a file of an old mailbox is to a copy, by its path there.
type Kind int

const (
	KindOther    Kind = iota // nothing to copy
	KindMessage              // a message
	KindKeywords             // the names of the messages' flags, in one folder
	KindOdd                  // a message by its place, but of no Maildir folder: it is only named
)

// KindOf says it for a path that is clean and relative.
func KindOf(path string) Kind {
	what, _, _ := parsePath(path)
	return map[where]Kind{isMessage: KindMessage, isKeywords: KindKeywords, isOdd: KindOdd}[what]
}

// FolderOf says whether path, that of a folder, is one of those with the
// messages, of the inbox or of a mail folder. A copy makes a folder here for
// each, also for one without mail.
func FolderOf(path string) bool {
	what, _, _ := parsePath(path + "/x")
	return what == isMessage
}

// RoundName says whether a name of a round is one that a copy may read below
// the mailbox: it leads to a message or to the names of the flags, and
// nowhere out of there.
func RoundName(name string) bool {
	_, ok := roundName(name)
	return ok
}

// Listed is what a line of a listing stands for.
type Listed byte

const (
	ListedFile    Listed = '-'
	ListedFolder  Listed = 'd'
	ListedMissing Listed = listedMissing // a message that is only named: a copy counts it as NotInFile
)

// WriteListed writes one line of a listing, as rsync would (list.go).
func WriteListed(w io.Writer, what Listed, size int64, at time.Time, path string) error {
	mode := "rw-------"
	if what == ListedFolder {
		mode = "rwx------"
	}
	at = at.UTC()
	_, err := fmt.Fprintf(w, "%c%s %d %d/%02d/%02d %02d:%02d:%02d %s\n", what, mode, size, at.Year(), at.Month(), at.Day(), at.Hour(), at.Minute(), at.Second(), rsynclist.Escape(path))
	return err
}
