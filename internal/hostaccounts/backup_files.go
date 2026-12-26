package hostaccounts

import (
	"bytes"
	"context"
	"encoding/json"
	"path"
	"strings"
	"time"
	"unicode/utf8"

	"sifruno/internal/sitefiles"
)

// One file or folder of a website's own backup: what a folder in the
// snapshot holds, and one name of it put back where it was or beside it
// under another name.

// BackupFile is one name in a folder of a snapshot. Type is "file",
// "folder", "link" or "other", as in the file manager; Size is a file's
// length, 0 for the rest. Modified is RFC 3339, empty when the backup has
// none that can be read.
type BackupFile struct {
	Name     string `json:"name"`
	Type     string `json:"type"`
	Size     uint64 `json:"size"`
	Modified string `json:"modified"`
}

// BackupFiles is a folder of a snapshot, by a path relative to the home
// ("" is the home). Skipped counts names the file manager cannot show, and
// Truncated says there were more than sitefiles.MaxEntries.
type BackupFiles struct {
	Path      string       `json:"path"`
	Entries   []BackupFile `json:"entries"`
	Skipped   int          `json:"skipped"`
	Truncated bool         `json:"truncated"`
}

// BackupFilesInput names one folder of one of the account's snapshots.
type BackupFilesInput struct {
	Snapshot string `json:"snapshot"`
	Path     string `json:"path"`
}

// RestoreFileInput restores the file or folder at Path, relative to the
// home. CopyAs is empty to put it back where it was: a file there is
// replaced, and a folder there keeps the files the backup does not have.
// Otherwise it is the new name, in the same folder, which must be free.
type RestoreFileInput struct {
	ExpectedRevision uint64 `json:"expected_revision"`
	Snapshot         string `json:"snapshot"`
	Path             string `json:"path"`
	CopyAs           string `json:"copy_as"`
	Reason           string `json:"reason"`
}

// RestoreFileResult says what was restored: Type is "file" or "folder",
// Files how many files and folders it holds, itself included, and Bytes
// the files' size.
type RestoreFileResult struct {
	Snapshot string `json:"snapshot"`
	Path     string `json:"path"`
	CopyAs   string `json:"copy_as"`
	Type     string `json:"type"`
	Files    uint64 `json:"files"`
	Bytes    uint64 `json:"bytes"`
}

// BackupFilesService is the part of the broker's backup surface that works
// on one file or folder. It is apart from BackupService so that existing
// implementations keep compiling; a caller asserts for it.
type BackupFilesService interface {
	ListBackupFiles(ctx context.Context, id string, in BackupFilesInput) (BackupFiles, error)
	RestoreBackupFile(ctx context.Context, id string, in RestoreFileInput, actor string) (RestoreFileResult, error)
}

// CopyLeft is in what a restore of one file or folder says when the copy it
// did not finish could not be removed again; the copy's hidden name follows.
const CopyLeft = "The unfinished copy could not be removed and is still there as "

// maxBackupFilesAnswer bounds a folder's list: sitefiles.MaxEntries names
// of at most 255 bytes, each byte six in JSON at most ("\u003c").
const maxBackupFilesAnswer = 9 << 20

func validBackupFiles(in BackupFilesInput) bool {
	_, ok := sitefiles.SplitPath(in.Path)
	return ok && snapshotIDPattern.MatchString(in.Snapshot)
}

// RestorablePath says whether one file or folder may be restored by this
// path. The home and public_html are not: their modes and access are the
// broker's (RestoreAccount restores them whole), and the home's locked
// folder is root's.
func RestorablePath(p string) bool {
	_, ok := sitefiles.SplitPath(p)
	return ok && p != "" && p != "public_html" && !sitefiles.Locked(p)
}

func validRestoreFile(in RestoreFileInput, actor string) bool {
	if in.ExpectedRevision == 0 || !snapshotIDPattern.MatchString(in.Snapshot) || !RestorablePath(in.Path) || !validText(in.Reason, 500) || !validText(actor, 120) {
		return false
	}
	return in.CopyAs == "" || ValidCopyName(in.Path, in.CopyAs)
}

// ValidCopyName says whether name can be the copy's of what is at p: one
// name, not the one it has, that may itself be restored to.
func ValidCopyName(p, name string) bool {
	return sitefiles.ValidName(name) && name != path.Base(p) && RestorablePath(besidePath(p, name))
}

// besidePath is name in the folder that holds p.
func besidePath(p, name string) string {
	if dir := path.Dir(p); dir != "." {
		return dir + "/" + name
	}
	return name
}

// includeOnly is the restic pattern that matches exactly this name at the
// top of what is restored, and everything in it when it is a folder: a
// leading slash anchors it, and a backslash takes the meaning from the
// characters restic's patterns use.
func includeOnly(name string) string {
	return "/" + strings.NewReplacer(`\`, `\\`, `*`, `\*`, `?`, `\?`, `[`, `\[`).Replace(name)
}

// nodeLines reads what restic ls --json writes, one JSON object to a line,
// while restic writes it, so a folder of any size takes no more memory than
// one line. each is called for every file, folder and link.
type nodeLines struct {
	rest []byte
	each func(lsNode)
	bad  bool
}

func (w *nodeLines) Write(p []byte) (int, error) {
	n := len(p)
	for len(p) > 0 {
		line, after, whole := bytes.Cut(p, []byte("\n"))
		if len(w.rest)+len(line) > 1<<20 {
			w.bad = true
			return 0, ErrUnavailable
		}
		w.rest, p = append(w.rest, line...), after
		if whole {
			w.end()
		}
	}
	return n, nil
}

// end reads the line gathered so far.
func (w *nodeLines) end() {
	if len(w.rest) == 0 {
		return
	}
	var node lsNode
	if json.Unmarshal(w.rest, &node) != nil {
		w.bad = true
	} else if node.MessageType == "node" {
		w.each(node)
	}
	w.rest = w.rest[:0]
}

// backupFileType is a restic node's type as the file manager names it.
func backupFileType(t string) string {
	switch t {
	case "file":
		return "file"
	case "dir":
		return "folder"
	case "symlink":
		return "link"
	}
	return "other"
}

// folderNodes gathers one folder's names out of restic's list of it. dir is
// its absolute path. kind is the folder's own type, "" when the snapshot
// does not have it.
type folderNodes struct {
	dir  string
	kind string
	out  BackupFiles
}

func (f *folderNodes) add(node lsNode) {
	if node.Path == f.dir {
		f.kind = backupFileType(node.Type)
		return
	}
	name, ok := strings.CutPrefix(node.Path, f.dir+"/")
	if !ok || strings.Contains(name, "/") {
		return
	}
	// restic writes a byte that is not UTF-8 as U+FFFD, so a name with one
	// may be another name than the one in the backup.
	if !sitefiles.ValidName(name) || strings.ContainsRune(name, utf8.RuneError) {
		f.out.Skipped++
		return
	}
	if len(f.out.Entries) >= sitefiles.MaxEntries {
		f.out.Truncated = true
		return
	}
	e := BackupFile{Name: name, Type: backupFileType(node.Type)}
	if e.Type == "file" {
		e.Size = node.Size
	}
	if t, err := time.Parse(time.RFC3339Nano, node.ModTime); err == nil {
		e.Modified = sitefiles.FormatModified(t)
	}
	f.out.Entries = append(f.out.Entries, e)
}

// treeNodes counts one file or folder with everything in it. at is its
// absolute path.
type treeNodes struct {
	at          string
	kind        string
	size, count uint64
}

func (t *treeNodes) add(node lsNode) {
	if node.Path == t.at {
		t.kind = backupFileType(node.Type)
	} else if !strings.HasPrefix(node.Path, t.at+"/") {
		return
	}
	t.count++
	if node.Type != "file" {
		return
	}
	if t.size+node.Size < t.size {
		t.size = ^uint64(0)
		return
	}
	t.size += node.Size
}
