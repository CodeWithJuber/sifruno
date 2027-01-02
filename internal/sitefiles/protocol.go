// Package sitefiles is the file manager's helper. The broker runs it as a
// website's own user, in that user's home, inside a transient unit in the
// account's slice; root never opens a path inside a tenant's home for it.
//
// One request goes in on stdin: a JSON line, then for write and upload
// exactly Size bytes. One answer comes out on stdout: a JSON line, then for
// read and download exactly the answered file's Size bytes. The broker
// treats the answer as the tenant's data: the helper runs with the tenant's
// rights, and the tenant's own processes may trace it, so every answer is
// bounded and checked again by ParseAnswer.
package sitefiles

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"sifruno/internal/htaccess"
)

// The operations, by the name the request carries.
const (
	OpList     = "list"
	OpRead     = "read"
	OpWrite    = "write"
	OpUpload   = "upload"
	OpDownload = "download"
	OpMkdir    = "mkdir"
	OpRename   = "rename"
	OpDelete   = "delete"
	OpMode     = "mode"
	// OpExtract unpacks the archive at Path (.zip, .tar, .tar.gz or .tgz,
	// read with Go's standard library only) into the folder at To. See
	// extract_linux.go for what it writes and what it refuses.
	OpExtract = "extract"
	// OpCompress packs a folder of the home, or names ticked in one folder,
	// into a new .zip in that folder, with Go's standard library only. See
	// compress_linux.go for what it packs and what it refuses.
	OpCompress = "compress"
	// OpCopy copies names ticked in one folder of the home into another
	// folder of the home, never over a name that is there. See copy_linux.go
	// for what it copies and what it refuses.
	OpCopy = "copy"
	// OpAccess is not the file manager's: the broker asks it for the access
	// rules of the .htaccess files in a site's folder, as a website applies
	// them (htaccess.LiveRules), so that root reads none of the tenant's
	// files for them.
	OpAccess = "access"
)

// Bounds. A path is relative to the home, at most MaxPathBytes long and
// MaxDepth names deep; each name is at most MaxNameBytes. The editor reads
// and writes text up to MaxTextBytes; an upload is at most MaxUploadBytes,
// a download at most MaxDownloadBytes. A list shows at most MaxEntries.
const (
	MaxPathBytes     = 1024
	MaxNameBytes     = 255
	MaxDepth         = 64
	MaxTextBytes     = 1 << 20
	MaxUploadBytes   = 64 << 20
	MaxDownloadBytes = 1 << 30
	MaxEntries       = 5000
	// MaxRequestLine bounds the JSON request line, which a compress's names
	// make the longest: MaxCompressNameBytes of names, each byte two in
	// JSON at most (a quote or a backslash; a control character is
	// refused), and two paths (TestTheLargestCompressRequestFitsItsLine).
	// MaxAnswerLine bounds the JSON answer line, which holds up to
	// MaxEntries entries.
	MaxRequestLine = 96 << 10
	MaxAnswerLine  = 4 << 20
)

// Extract bounds. The helper runs in the account's slice, so its memory and
// time are the account's own, and the disk quota bounds what it can write;
// these bounds refuse an archive that would only fail there, before
// anything is written, and keep one extract from filling the disk of an
// account without a quota.
//
//   - MaxExtractEntries: the archive's entries, and the files and folders
//     an extract makes (a folder an entry only implies counts too). A
//     WordPress site with many plugins has 20 000 to 40 000 files and a
//     Magento store with its vendor folder about 80 000. The helper keeps
//     one record per entry and the entry's name, which a tar can make up
//     to a MiB long (PAX). So the names it keeps are bounded too, 32 MiB
//     in all, as the bytes of a zip's directory are (extract_linux.go);
//     past either bound the archive is refused as too_many before anything
//     is written. 100 000 entries with paths of 300 bytes take under
//     32 MiB. The helper's memory is a few times those 32 MiB, not within
//     them: Go's zip reader keeps a record of about 200 bytes for every
//     entry of the directory before they can be counted, so a zip whose
//     directory is just under 32 MiB of the smallest records (625 113 of
//     them) took 134 to 140 MiB resident (125 MiB of heap) before it was
//     refused as too_many, and a tar of 600 names of a MiB 55 to 63 MiB
//     (sifruno-files, two runs on 2026-12-12). That is about half the
//     least memory an account may have (256 MiB), which the helper shares
//     with the website's own processes; a helper the account's slice ends
//     for memory while it reads the directory or the names has written
//     nothing yet.
//   - MaxExtractBytes: the files' total size once unpacked, 4 GiB.
//   - MaxExtractFileBytes: one file, the same 1 GiB a download may be.
//   - MaxExtractRatio: an archive whose files total more than
//     ExtractRatioFloor (16 MiB) may unpack to at most 200 times its own
//     size. Site files and SQL dumps pack 3 to 20 times; deflate cannot
//     pack past about 1 000 times, and a zip bomb is built near that, so
//     200 refuses the bomb from its directory alone and keeps every real
//     site. Small archives are left alone: a few KiB of repeated text may
//     pack far better, and it cannot fill a disk.
const (
	MaxExtractEntries   = 100_000
	MaxExtractBytes     = 4 << 30
	MaxExtractFileBytes = MaxDownloadBytes
	MaxExtractRatio     = 200
	ExtractRatioFloor   = 16 << 20
)

// Compress bounds. Like an extract, a compress runs in the account's slice,
// with the account's memory, and the disk quota bounds what it writes;
// these bounds refuse a folder that would only fail there, before anything
// is written.
//
//   - MaxCompressEntries: every name a compress reads in the folders it
//     packs, those it leaves out included, 100 000, as an extract makes at
//     most. Go's zip writer keeps a record of each file and folder it packs,
//     with its name, until it writes the zip's directory at the end, so the
//     names a compress reads are bounded too, 32 MiB in all, as an
//     extract's are; past either bound the folder is refused as too_many.
//   - MaxCompressBytes: the files packed, 4 GiB, as an extract unpacks at
//     most.
//   - MaxCompressNames: the names ticked in one folder, 1 000 (the panel
//     ticks at most the names one list shows, MaxEntries; more than this
//     many is the folder itself, which a compress packs by its path), and
//     MaxCompressNameBytes their bytes in all, 32 KiB.
//   - CompressTime: a compress that has not finished packing after 13
//     minutes stops, removes what it wrote and answers time_limit. The
//     broker ends the helper at 15 minutes, its time for a transfer
//     (hostaccounts' fileTransferTimeout), with no chance to remove
//     anything; the two minutes between are for writing the zip's
//     directory, syncing it to the disk and moving it into place.
const (
	MaxCompressEntries   = 100_000
	MaxCompressBytes     = 4 << 30
	MaxCompressNames     = 1000
	MaxCompressNameBytes = 32 << 10
	CompressTime         = 13 * time.Minute
)

// A copy is bounded as a compress is: the same names read
// (MaxCompressEntries and 32 MiB of names), bytes (MaxCompressBytes), names
// ticked (MaxCompressNames, MaxCompressNameBytes) and time (CompressTime,
// before the broker's 15-minute limit for a transfer).

// EmptyZipBytes is the size of a zip with no entry: its end record alone.
const EmptyZipBytes = 22

// Request is one operation. Path names the file or folder, relative to the
// home ("" is the home itself, for list only). To is a rename's new path.
// For extract, Path is the archive and To the folder it unpacks into: ""
// is the home; a folder that is not there yet is made, in a folder that
// is. For compress, To is the new .zip, which must end in ".zip" and must
// not be there yet. Without Names, Path is the folder to pack and To goes
// beside it, in the folder that holds it; with Names, Path is the folder
// that holds the names ticked in it, and To goes in that folder too. Names
// is a compress's and a copy's only: one name each, in Path, given once,
// never To's name. For copy, Path is the folder that holds the ticked
// Names (at least one), and To the folder, there already, they are copied
// into: another folder than Path, never a ticked folder or one inside it. Size is how many bytes follow the line for write and upload. Mode
// is the permission bits for mode, as three or four octal digits ("0644");
// setuid, setgid and sticky are refused. Overwrite lets an upload, or an
// extract, replace a file. A write's ExpectedVersion is the Version the editor opened: the
// write fails with "changed" unless the file still has it. Empty makes a
// new file only: the write fails with "exists" if the name is taken.
type Request struct {
	Op              string   `json:"op"`
	Path            string   `json:"path"`
	To              string   `json:"to,omitempty"`
	Size            int64    `json:"size,omitempty"`
	Mode            string   `json:"mode,omitempty"`
	Overwrite       bool     `json:"overwrite,omitempty"`
	ExpectedVersion string   `json:"expected_version,omitempty"`
	Names           []string `json:"names,omitempty"`
	// Git is a Git connect's settings, and no other operation's (git.go).
	Git *GitSource `json:"git,omitempty"`
	// Replace answers a Git deploy's Question: it replaces the files the
	// question named. Unless makes a deploy do nothing while the branch's
	// newest commit is this one.
	Replace string `json:"replace,omitempty"`
	Unless  string `json:"unless,omitempty"`
	// Branch is the branch a Git pack is made of (git_preview.go).
	Branch string `json:"branch,omitempty"`
	// Item is the trash item a restore or a purge is of (trash.go).
	Item string `json:"item,omitempty"`
	// Sweep asks a list, a delete, a trash or a list of the trash to remove
	// the items the trash has kept for TrashKeepDays. The broker sets it
	// for a website that may be changed.
	Sweep bool `json:"sweep,omitempty"`
}

// Entry is one name in a folder, or the file an operation read, wrote or
// made. Type is "file", "folder", "link" or "other" (a device, socket or
// pipe), from lstat: a link is shown as a link and never followed. Size is
// a file's length (0 for the rest). Mode is the permission bits as four
// octal digits. Modified is the modified time, RFC 3339 in UTC with
// nanoseconds. Version, for a file only, is 16 hex digits that change when
// the file is replaced or changed: a hash of its device, inode, size and
// modified and change times. The kernel stamps times at a coarse tick, so
// the modified time alone can stay the same across two quick writes.
type Entry struct {
	Name     string `json:"name"`
	Type     string `json:"type"`
	Size     int64  `json:"size"`
	Mode     string `json:"mode"`
	Modified string `json:"modified"`
	Version  string `json:"version,omitempty"`
}

// Answer is the helper's reply. Error is empty on success, or one of the
// codes below. A list fills Entries (sorted by name), Skipped (names the
// file manager cannot show: not UTF-8, control characters, too long) and
// Truncated (more than MaxEntries names). An access request fills Access,
// an extract Extract, a compress Compress, a copy Copy, a Git operation Git,
// an operation on the trash (IsTrash) Trash.
// Every other success fills File.
type Answer struct {
	Error     string                   `json:"error,omitempty"`
	Entries   []Entry                  `json:"entries,omitempty"`
	Skipped   int                      `json:"skipped,omitempty"`
	Truncated bool                     `json:"truncated,omitempty"`
	File      *Entry                   `json:"file,omitempty"`
	Access    *htaccess.LiveConversion `json:"access,omitempty"`
	Extract   *ExtractResult           `json:"extract,omitempty"`
	Compress  *CompressResult          `json:"compress,omitempty"`
	Copy      *CopyResult              `json:"copy,omitempty"`
	Git       *GitStatus               `json:"git,omitempty"`
	Trash     *TrashAnswer             `json:"trash,omitempty"`
	// Detail is what git said, on a refusal of a Git operation only.
	Detail string `json:"detail,omitempty"`
}

// ExtractResult says what an extract did. NewFolder is whether it made the
// destination folder. Files and Folders are the files and folders it put
// in place (a folder that was there already is not counted), Replaced how
// many of those files took the place of a file of the same name, and Bytes
// the size of the files it put in place. Links (symbolic and hard links),
// Special (devices, pipes, sockets) and Unusable (a name that is not UTF-8,
// holds a control character, or makes a path over the bounds) are entries
// it skipped; none of them is ever made. NotPlaced is files and folders it
// unpacked but could not put in place because the destination changed
// while it did (a name appeared, or a folder became a link), and Denied
// those the user's own permissions kept out of a folder (one made
// read-only meanwhile: a folder that is so before the extract starts, and
// that the archive adds or replaces a name in, refuses it as permission).
// Both are removed with the hidden folder they were unpacked in; that
// folder itself (.sifruno-<random>.tmp, empty by then) stays in the
// destination when the destination's own permissions changed while the
// archive was extracted (made read-only), as the user may no longer
// remove a name there; the file manager lists it, and delete removes it
// once the destination is writable again.
type ExtractResult struct {
	NewFolder bool  `json:"new_folder"`
	Files     int   `json:"files"`
	Folders   int   `json:"folders"`
	Replaced  int   `json:"replaced"`
	Bytes     int64 `json:"bytes"`
	Links     int   `json:"links"`
	Special   int   `json:"special"`
	Unusable  int   `json:"unusable"`
	NotPlaced int   `json:"not_placed"`
	Denied    int   `json:"denied"`
}

// CompressResult says what a compress packed. Files and Folders are the
// files and folders in the .zip, Bytes the files' size before packing, and
// Size the .zip's own size. Links (symbolic links), Special (devices,
// pipes, sockets), Locked (the home's LockedFolder, when it is ticked) and
// Unusable (a name that is not UTF-8 or holds a control character, or a
// folder past MaxDepth or MaxPathBytes from the home) are names it left
// out; none of them is read, and a folder left out is not looked into.
type CompressResult struct {
	Files    int   `json:"files"`
	Folders  int   `json:"folders"`
	Bytes    int64 `json:"bytes"`
	Size     int64 `json:"size"`
	Links    int   `json:"links"`
	Special  int   `json:"special"`
	Locked   int   `json:"locked"`
	Unusable int   `json:"unusable"`
}

// CopyResult says what a copy did. Files and Folders are the files and
// folders it made in the destination, Bytes the files' size. Links
// (symbolic links), Special (devices, pipes, sockets) and Unusable (a name
// that is not UTF-8 or holds a control character, or a path past MaxDepth
// or MaxPathBytes from the home, where it is or where its copy would go)
// are names it left out; none of them is read or made, and a folder left
// out is not looked into.
type CopyResult struct {
	Files    int   `json:"files"`
	Folders  int   `json:"folders"`
	Bytes    int64 `json:"bytes"`
	Links    int   `json:"links"`
	Special  int   `json:"special"`
	Unusable int   `json:"unusable"`
}

// LockedFolder is OpenLiteSpeed's working folder in each website's home:
// the PHP of a site in its own namespace has .lsns/tmp as its /tmp, and the
// web server makes the folder again whenever it is gone (seen on a real
// server on 2026-11-27, where nothing else was in a new site's home). None
// of it is the owner's, so the file manager changes nothing in it: the
// panel and the helper (Validate, answering locked) refuse a write, upload,
// mkdir, delete, mode change or rename of a path there or a rename into it
// (Locked), while list, read, download and access still read it; an
// extract refuses an
// archive any entry of which would land there (locked), and a compress
// refuses to pack anything in it (locked) and leaves it out, unread, when
// it is ticked in the home.
const LockedFolder = ".lsns"

// CopyLocked reports whether a copy reads or writes the home's
// LockedFolder: either folder is in it, or a ticked name is it, where it is
// (in the home) or where its copy would go (into the home).
func CopyLocked(r Request) bool {
	if Locked(r.Path) || Locked(r.To) {
		return true
	}
	return (r.Path == "" || r.To == "") && slices.Contains(r.Names, LockedFolder)
}

// Locked reports whether path, relative to the home, is LockedFolder or a
// path inside it. Only the home's own .lsns is locked: public_html/.lsns is
// an ordinary name.
func Locked(path string) bool {
	return path == LockedFolder || strings.HasPrefix(path, LockedFolder+"/")
}

// The error codes an answer can carry.
const (
	ErrInvalid     = "invalid"      // the request breaks a rule above
	ErrNotFound    = "not_found"    // the path, or a folder on it, is not there
	ErrExists      = "exists"       // the new name is taken
	ErrNotAFolder  = "not_a_folder" // a name on the path is not a folder
	ErrIsAFolder   = "is_a_folder"  // a folder where a file was asked for
	ErrNotAFile    = "not_a_file"   // a device, socket or pipe
	ErrIsLink      = "is_link"      // the path is, or goes through, a link
	ErrTooLarge    = "too_large"    // over the operation's size bound
	ErrBinary      = "binary"       // not UTF-8 text, or holds a NUL byte
	ErrChanged     = "changed"      // modified since ExpectedVersion
	ErrPermission  = "permission"   // the user's own permissions refused it
	ErrQuota       = "quota"        // the account's disk quota is full
	ErrNoSpace     = "no_space"     // the disk is full
	ErrTooDeep     = "too_deep"     // a folder too deep to delete
	ErrFailed      = "failed"       // anything else
	ErrUnsupported = "unsupported"  // the filesystem cannot do it: a move between disks, or a rename that never replaces a name
	// An extract's own refusals. It also answers too_large (a file, the
	// total, or the packing ratio over its bound), exists (a file of the
	// same name without Overwrite, or the new folder's name taken while it
	// ran), is_link, not_a_folder, is_a_folder and not_a_file (a name in the
	// destination in the archive's way), permission (the archive is not
	// readable, or a folder it would add or replace a name in, or the one a
	// new destination would be made in, is not writable by the user),
	// no_space (less free room than the archive unpacks to and a margin,
	// before it starts, or a full disk while it runs: the check before is
	// no reservation, so other writes, other extracts among them, may take
	// the room meanwhile, and each extract the disk fills under is undone)
	// and changed (a tar that differed the second time it was read).
	ErrNotArchive = "not_archive"  // damaged, empty, password-protected, or a compression Go cannot read
	ErrUnsafe     = "unsafe_entry" // an entry's name leaves the folder, or the archive names one path twice
	ErrTooMany    = "too_many"     // over MaxExtractEntries entries, files and folders, or a zip's directory or a tar's names over 32 MiB
	ErrLocked     = "locked"       // the path changed, the destination, or an entry's place, is in LockedFolder
	// A compress's own refusal. It also answers exists (To is taken, or was
	// taken while it packed), not_found, is_link and not_a_folder (the
	// folder, or a ticked name, is not there, is a link or is a file),
	// locked (the folder is in LockedFolder), permission (a folder or file
	// it packs is not readable by the user, or the folder the .zip goes in
	// is not writable), too_many and too_large (over the compress bounds),
	// and no_space and quota (less free room than the files and a margin
	// before it starts, or a full disk or quota while it writes).
	ErrTimeLimit = "time_limit" // a compress still packing, or a copy still copying, after CompressTime
	// A move to the trash, and the trash's operations, also answer these:
	ErrTrashFull    = "trash_full"    // the trash holds MaxTrashItems items
	ErrTrashBlocked = "trash_blocked" // a file or link, or another's folder, is at the trash folder's name
	// A copy answers exists (a ticked name is taken in the destination,
	// before anything is written or while it copied), not_found, is_link and
	// not_a_folder (either folder, or a ticked name, is not there, is or goes
	// through a link, or is a file), locked (either folder is in
	// LockedFolder, or LockedFolder is ticked), permission (a ticked file or
	// folder is not readable, or the destination not writable, by the user),
	// too_many, too_large, time_limit, no_space and quota as a compress does,
	// and changed (what was ticked changed while it was copied). Every
	// failure removes what the copy wrote.
)

var errorCodes = map[string]bool{ErrInvalid: true, ErrNotFound: true, ErrExists: true, ErrNotAFolder: true, ErrIsAFolder: true, ErrNotAFile: true, ErrIsLink: true, ErrTooLarge: true, ErrBinary: true, ErrChanged: true, ErrPermission: true, ErrQuota: true, ErrNoSpace: true, ErrTooDeep: true, ErrFailed: true, ErrUnsupported: true, ErrNotArchive: true, ErrUnsafe: true, ErrTooMany: true, ErrLocked: true, ErrTimeLimit: true, ErrTrashFull: true, ErrTrashBlocked: true}

// ErrorCode reports whether code is one an answer may carry.
func ErrorCode(code string) bool { return errorCodes[code] }

var modePattern = regexp.MustCompile(`^0?[0-7]{3}$`)

// ValidName accepts one name in a folder: 1 to MaxNameBytes bytes of
// UTF-8, no slash, no control character, and not "." or "..".
func ValidName(name string) bool {
	if name == "" || len(name) > MaxNameBytes || name == "." || name == ".." || !utf8.ValidString(name) || strings.ContainsRune(name, '/') {
		return false
	}
	return !strings.ContainsFunc(name, unicode.IsControl)
}

// SplitPath checks a path relative to the home and returns its names; ""
// is the home itself and returns none. An absolute path, an empty name
// ("a//b", a leading or trailing slash), ".", "..", a NUL or other control
// character, or a path over the bounds is refused.
func SplitPath(p string) ([]string, bool) {
	if p == "" {
		return nil, true
	}
	if len(p) > MaxPathBytes {
		return nil, false
	}
	names := strings.Split(p, "/")
	if len(names) > MaxDepth {
		return nil, false
	}
	for _, n := range names {
		if !ValidName(n) {
			return nil, false
		}
	}
	return names, true
}

// ParseMode reads a mode request's permission bits.
func ParseMode(s string) (uint32, bool) {
	if !modePattern.MatchString(s) {
		return 0, false
	}
	var m uint32
	for _, c := range s {
		m = m*8 + uint32(c-'0')
	}
	return m, m <= 0o777
}

// ArchiveKind names the format extract reads a file as, from its name's
// ending in any case: "zip", "tar" or "tar.gz" (also .tgz); "" for any
// other name.
func ArchiveKind(name string) string {
	lower := strings.ToLower(name)
	switch {
	case strings.HasSuffix(lower, ".tar.gz"), strings.HasSuffix(lower, ".tgz"):
		return "tar.gz"
	case strings.HasSuffix(lower, ".tar"):
		return "tar"
	case strings.HasSuffix(lower, ".zip"):
		return "zip"
	}
	return ""
}

// Validate checks a request against its operation: each operation takes
// exactly its own fields. A request that is valid but would change the
// home's LockedFolder (lockedChange) is refused with errLocked.
func Validate(r Request) error {
	if IsGit(r.Op) {
		if !validGit(r) || r.Item != "" || r.Sweep {
			return errInvalid
		}
		return nil
	}
	names, ok := SplitPath(r.Path)
	if !ok || r.Git != nil || r.Unless != "" || r.Replace != "" || r.Branch != "" || (r.Names != nil && r.Op != OpCompress && r.Op != OpCopy) ||
		(r.Sweep && !validSweep(r.Op)) || (r.Item != "") != (r.Op == OpTrashRestore || r.Op == OpTrashPurge) {
		return errInvalid
	}
	modified := r.ExpectedVersion == "" || versionPattern.MatchString(r.ExpectedVersion)
	plain := r.To == "" && r.Size == 0 && r.Mode == "" && !r.Overwrite && r.ExpectedVersion == ""
	target := len(names) > 0
	switch r.Op {
	case OpList:
		ok = plain
	case OpTrashList, OpTrashEmpty:
		ok = plain && !target
	case OpTrashRestore, OpTrashPurge:
		ok = plain && !target && TrashID(r.Item)
	case OpTrash:
		ok = plain && target && !InTrash(r.Path)
	case OpRead, OpDownload, OpMkdir, OpDelete:
		ok = plain && target
	case OpWrite:
		ok = target && r.To == "" && r.Mode == "" && !r.Overwrite && modified && r.Size >= 0 && r.Size <= MaxTextBytes
	case OpUpload:
		ok = target && r.To == "" && r.Mode == "" && r.ExpectedVersion == "" && r.Size >= 0 && r.Size <= MaxUploadBytes
	case OpRename:
		to, valid := SplitPath(r.To)
		ok = target && valid && len(to) > 0 && r.Size == 0 && r.Mode == "" && !r.Overwrite && r.ExpectedVersion == "" &&
			r.To != r.Path && !strings.HasPrefix(r.To, r.Path+"/")
	case OpMode:
		_, valid := ParseMode(r.Mode)
		ok = target && valid && r.To == "" && r.Size == 0 && !r.Overwrite && r.ExpectedVersion == ""
	case OpAccess:
		ok = plain && target
	case OpExtract:
		_, valid := SplitPath(r.To)
		ok = target && valid && ArchiveKind(names[len(names)-1]) != "" && r.Size == 0 && r.Mode == "" && r.ExpectedVersion == "" &&
			r.To != r.Path && !strings.HasPrefix(r.To, r.Path+"/")
	case OpCompress:
		ok = validCompress(r, names)
	case OpCopy:
		ok = validCopy(r)
	default:
		ok = false
	}
	if !ok {
		return errInvalid
	}
	if lockedChange(r) {
		return errLocked
	}
	return nil
}

var (
	errInvalid = errors.New("invalid file request")
	errLocked  = errors.New("file request changes the locked folder")
)

// lockedChange reports whether a write, upload, mkdir, delete, mode change
// or rename names a path in the home's LockedFolder, as what it changes or,
// for a rename, where it goes. Extract, compress and copy check their own
// (Serve and validCopy); list, read, download and access only read.
func lockedChange(r Request) bool {
	switch r.Op {
	case OpWrite, OpUpload, OpMkdir, OpDelete, OpMode, OpRename, OpTrash:
		return Locked(r.Path) || Locked(r.To)
	}
	return false
}

// validCompress checks a compress's fields: To a .zip beside the folder at
// Path, or, with Names, in it; each ticked name one name, given once, and
// not the .zip's.
func validCompress(r Request, names []string) bool {
	to, ok := SplitPath(r.To)
	if !ok || len(to) == 0 || ArchiveKind(to[len(to)-1]) != "zip" || r.Size != 0 || r.Mode != "" || r.Overwrite || r.ExpectedVersion != "" {
		return false
	}
	folder := names
	if len(r.Names) == 0 {
		if len(names) == 0 || r.To == r.Path {
			return false
		}
		folder = names[:len(names)-1]
	}
	if !slices.Equal(to[:len(to)-1], folder) || len(r.Names) > MaxCompressNames {
		return false
	}
	seen := map[string]bool{to[len(to)-1]: true}
	total := 0
	for _, n := range r.Names {
		if !ValidName(n) || seen[n] {
			return false
		}
		seen[n] = true
		total += len(n)
	}
	return total <= MaxCompressNameBytes
}

// validCopy checks a copy's fields: To another folder than Path, never a
// ticked folder or inside one; at least one ticked name, each one name and
// given once, within the compress bounds; and nothing copied out of the
// home's LockedFolder or into it, a ticked name that would become it in
// the home included.
func validCopy(r Request) bool {
	if _, ok := SplitPath(r.To); !ok || r.To == r.Path || r.Size != 0 || r.Mode != "" || r.Overwrite || r.ExpectedVersion != "" {
		return false
	}
	if CopyLocked(r) {
		return false
	}
	if len(r.Names) == 0 || len(r.Names) > MaxCompressNames {
		return false
	}
	seen := map[string]bool{}
	total := 0
	for _, n := range r.Names {
		if !ValidName(n) || seen[n] {
			return false
		}
		ticked := n
		if r.Path != "" {
			ticked = r.Path + "/" + n
		}
		if r.To == ticked || strings.HasPrefix(r.To, ticked+"/") {
			return false
		}
		seen[n] = true
		total += len(n)
	}
	return total <= MaxCompressNameBytes
}

// validModified accepts a time as an Entry shows it.
func validModified(s string) bool {
	if len(s) > 40 {
		return false
	}
	t, err := time.Parse(time.RFC3339Nano, s)
	return err == nil && FormatModified(t) == s
}

// FormatModified is the one form a modified time takes in an Entry.
func FormatModified(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }

// EncodeLine is a request or answer as its line, newline included.
func EncodeLine(v any) ([]byte, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// ReadLine reads one line of at most limit bytes, newline included, and
// returns it without the newline. A longer line, or input that ends before
// the newline, is an error.
func ReadLine(r *bufio.Reader, limit int) ([]byte, error) {
	var line []byte
	for {
		chunk, err := r.ReadSlice('\n')
		if len(line)+len(chunk) > limit {
			return nil, errInvalid
		}
		line = append(line, chunk...)
		if err == nil {
			return line[:len(line)-1], nil
		}
		if !errors.Is(err, bufio.ErrBufferFull) {
			return nil, err
		}
	}
}

// decodeStrict decodes exactly one JSON object with no unknown field and
// nothing after it. More() alone would let a stray "}" or "]" through.
func decodeStrict(line []byte, out any) error {
	d := json.NewDecoder(bytes.NewReader(line))
	d.DisallowUnknownFields()
	if err := d.Decode(out); err != nil {
		return errInvalid
	}
	if _, err := d.Token(); !errors.Is(err, io.EOF) {
		return errInvalid
	}
	return nil
}

// ParseRequest reads a request line and checks it: errLocked for a change
// to the home's LockedFolder, errInvalid for any other refusal.
func ParseRequest(line []byte) (Request, error) {
	var r Request
	if !utf8.Valid(line) || decodeStrict(line, &r) != nil {
		return Request{}, errInvalid
	}
	if err := Validate(r); err != nil {
		return Request{}, err
	}
	return r, nil
}

// ValidEntry checks an entry as an answer may carry it.
func ValidEntry(e Entry) bool {
	if !ValidName(e.Name) || !validModified(e.Modified) || !modePattern4.MatchString(e.Mode) || e.Size < 0 {
		return false
	}
	switch e.Type {
	case "file":
		return versionPattern.MatchString(e.Version)
	case "folder", "link", "other":
		return e.Size == 0 && e.Version == ""
	}
	return false
}

// A listed mode is four octal digits and may carry setuid, setgid or sticky
// bits; a mode request may not set them.
var modePattern4 = regexp.MustCompile(`^[0-7]{4}$`)

var versionPattern = regexp.MustCompile(`^[0-9a-f]{16}$`)

// ParseAnswer reads the helper's answer line for a request and checks that
// it has the shape that operation answers with. The answer comes from a
// process that runs as the tenant, so nothing in it is trusted: every name,
// count and size is checked against the bounds.
func ParseAnswer(r Request, line []byte) (Answer, error) {
	var a Answer
	if !utf8.Valid(line) || decodeStrict(line, &a) != nil {
		return Answer{}, errInvalid
	}
	if a.Error != "" {
		if !ErrorCode(a.Error) || a.Entries != nil || a.Skipped != 0 || a.Truncated || a.File != nil || a.Access != nil || a.Extract != nil || a.Compress != nil || a.Copy != nil ||
			a.Git != nil || a.Trash != nil || (a.Detail != "" && !IsGit(r.Op)) || !ValidDetail(a.Detail) {
			return Answer{}, errInvalid
		}
		return a, nil
	}
	if a.Detail != "" || IsGit(r.Op) != (a.Git != nil) || IsTrash(r.Op) != (a.Trash != nil) {
		return Answer{}, errInvalid
	}
	if a.Trash != nil {
		if a.Entries != nil || a.Skipped != 0 || a.Truncated || a.File != nil || a.Access != nil || a.Extract != nil || a.Compress != nil || a.Copy != nil || a.Git != nil || !validTrashAnswer(r, *a.Trash) {
			return Answer{}, errInvalid
		}
		return a, nil
	}
	if a.Git != nil {
		if a.Entries != nil || a.Skipped != 0 || a.Truncated || a.File != nil || a.Access != nil || a.Extract != nil || a.Compress != nil || a.Copy != nil || !ValidGitStatus(r.Op, *a.Git) {
			return Answer{}, errInvalid
		}
		return a, nil
	}
	if (r.Op == OpAccess) != (a.Access != nil) || (r.Op == OpExtract) != (a.Extract != nil) || (r.Op == OpCompress) != (a.Compress != nil) || (r.Op == OpCopy) != (a.Copy != nil) {
		return Answer{}, errInvalid
	}
	if r.Op == OpCopy {
		if a.Entries != nil || a.Skipped != 0 || a.Truncated || a.File != nil || !validCopied(*a.Copy, r) {
			return Answer{}, errInvalid
		}
		return a, nil
	}
	if r.Op == OpCompress {
		if a.Entries != nil || a.Skipped != 0 || a.Truncated || a.File != nil || !validCompressed(*a.Compress, r) {
			return Answer{}, errInvalid
		}
		return a, nil
	}
	if r.Op == OpExtract {
		if a.Entries != nil || a.Skipped != 0 || a.Truncated || a.File != nil || !validExtract(*a.Extract, r.Overwrite) {
			return Answer{}, errInvalid
		}
		return a, nil
	}
	if r.Op == OpAccess {
		if a.Entries != nil || a.Skipped != 0 || a.Truncated || a.File != nil || !validAccess(*a.Access) {
			return Answer{}, errInvalid
		}
		return a, nil
	}
	if r.Op == OpList {
		if a.File != nil || len(a.Entries) > MaxEntries || a.Skipped < 0 || a.Skipped > 1<<30 {
			return Answer{}, errInvalid
		}
		seen := map[string]bool{}
		for _, e := range a.Entries {
			if !ValidEntry(e) || seen[e.Name] {
				return Answer{}, errInvalid
			}
			seen[e.Name] = true
		}
		return a, nil
	}
	if a.Entries != nil || a.Skipped != 0 || a.Truncated || a.File == nil || !ValidEntry(*a.File) {
		return Answer{}, errInvalid
	}
	names, _ := SplitPath(r.Path)
	want := names[len(names)-1]
	if r.Op == OpRename {
		to, _ := SplitPath(r.To)
		want = to[len(to)-1]
	}
	f := *a.File
	if f.Name != want {
		return Answer{}, errInvalid
	}
	switch r.Op {
	case OpRead:
		if f.Type != "file" || f.Size > MaxTextBytes {
			return Answer{}, errInvalid
		}
	case OpDownload:
		if f.Type != "file" || f.Size > MaxDownloadBytes {
			return Answer{}, errInvalid
		}
	case OpWrite, OpUpload:
		if f.Type != "file" || f.Size != r.Size {
			return Answer{}, errInvalid
		}
	case OpMkdir:
		if f.Type != "folder" {
			return Answer{}, errInvalid
		}
	case OpMode:
		if m, _ := ParseMode(r.Mode); f.Mode != formatMode(m) || f.Type == "link" {
			return Answer{}, errInvalid
		}
	}
	return a, nil
}

// validExtract bounds an extract's counts: none below zero, the entries it
// made, left out or skipped each within MaxExtractEntries, a file replaced
// only when the request let it, and the bytes within MaxExtractBytes.
func validExtract(x ExtractResult, overwrite bool) bool {
	for _, n := range []int{x.Files, x.Folders, x.Replaced, x.Links, x.Special, x.Unusable, x.NotPlaced, x.Denied} {
		if n < 0 || n > MaxExtractEntries {
			return false
		}
	}
	return x.Files+x.Folders+x.NotPlaced+x.Denied <= MaxExtractEntries && x.Links+x.Special+x.Unusable <= MaxExtractEntries &&
		x.Replaced <= x.Files && (overwrite || x.Replaced == 0) && x.Bytes >= 0 && x.Bytes <= MaxExtractBytes
}

// validCompressed bounds a compress's counts: none below zero, all the
// names it read within MaxCompressEntries, the locked folder left out only
// when it was ticked in the home, the bytes within MaxCompressBytes, and
// the .zip's size at least an empty zip's and at most what the files take
// unpacked, deflate's overhead for data that does not pack (5 bytes in 64
// KiB, well within 1 in 1 024), and each entry's records: a local header,
// a data descriptor and a directory record of under 160 bytes with their
// extra fields, and the name twice, at most MaxPathBytes and a slash.
func validCompressed(c CompressResult, r Request) bool {
	locked := 0
	if r.Path == "" && slices.Contains(r.Names, LockedFolder) {
		locked = 1
	}
	total := 0
	for _, n := range []int{c.Files, c.Folders, c.Links, c.Special, c.Locked, c.Unusable} {
		if n < 0 || n > MaxCompressEntries {
			return false
		}
		total += n
	}
	if total > MaxCompressEntries || c.Locked > locked || c.Bytes < 0 || c.Bytes > MaxCompressBytes {
		return false
	}
	most := c.Bytes + c.Bytes>>10 + int64(c.Files+c.Folders+1)*(2*MaxPathBytes+512)
	return c.Size >= EmptyZipBytes && c.Size <= most
}

// validCopied bounds a copy's counts: none below zero, all within
// MaxCompressEntries, at least one for each ticked name (each is copied or
// left out), and the bytes within MaxCompressBytes.
func validCopied(c CopyResult, r Request) bool {
	total := 0
	for _, n := range []int{c.Files, c.Folders, c.Links, c.Special, c.Unusable} {
		if n < 0 || n > MaxCompressEntries {
			return false
		}
		total += n
	}
	return total >= len(r.Names) && total <= MaxCompressEntries && c.Bytes >= 0 && c.Bytes <= MaxCompressBytes && (c.Files > 0 || c.Bytes == 0)
}

// validAccess bounds an access answer: its counts, and every word in it a
// bounded text without control characters. What the rules mean is the
// broker's to check (olsweb.CheckFolders) before any reaches the config.
func validAccess(a htaccess.LiveConversion) bool {
	word := func(s string, limit int) bool {
		return len(s) <= limit && !strings.ContainsFunc(s, unicode.IsControl)
	}
	words := func(list []string, count, limit int) bool {
		if len(list) > count {
			return false
		}
		for _, s := range list {
			if !word(s, limit) {
				return false
			}
		}
		return true
	}
	if a.Rules == nil || len(a.Rules) > htaccess.MaxLiveRules || len(a.Refused) > htaccess.MaxLiveRefused {
		return false
	}
	for _, r := range a.Rules {
		if !word(r.File, MaxPathBytes) || !word(r.Path, MaxPathBytes) || !word(string(r.Hosts.Kind), 16) ||
			!words(r.Hosts.Networks, htaccess.MaxRuleNetworks, 64) || !words(r.Allow, htaccess.MaxRuleNames, MaxNameBytes) {
			return false
		}
		if r.Realm != nil && (!word(r.Realm.Name, 128) || !word(r.Realm.UserFile, MaxPathBytes) || !words(r.Realm.Users, htaccess.MaxRealmUsers, 64)) {
			return false
		}
		if r.Deny != nil && (!words(r.Deny.Exact, htaccess.MaxRuleNames, MaxNameBytes) || !words(r.Deny.Endings, htaccess.MaxRuleNames-len(r.Deny.Exact), MaxNameBytes)) {
			return false
		}
	}
	for _, r := range a.Refused {
		if !word(r.File, MaxPathBytes) || r.Line < 0 || r.Line > 1<<24 || !word(r.Directive, 256) || !word(r.Cause, 64) || !word(r.Reason, 1024) {
			return false
		}
	}
	return true
}

func formatMode(m uint32) string {
	const digits = "01234567"
	return string([]byte{digits[(m>>9)&7], digits[(m>>6)&7], digits[(m>>3)&7], digits[m&7]})
}

// Streams reports whether an answer to this operation is followed by the
// file's bytes.
func Streams(op string) bool { return op == OpRead || op == OpDownload }

// Sends reports whether a request for this operation is followed by Size
// bytes.
func Sends(op string) bool { return op == OpWrite || op == OpUpload }

// Text reports whether b is text the editor may show and save: UTF-8 with
// no NUL byte.
func Text(b []byte) bool { return utf8.Valid(b) && bytes.IndexByte(b, 0) < 0 }
