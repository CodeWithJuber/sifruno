package pleskbackup

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"io"
	"path"
	"regexp"
	"strings"

	"sifruno/internal/cpmove"
	"sifruno/internal/cyberbackup"
)

// Refusal is a Plesk backup this server does not move, in plain words that
// say what to do. Text is ASCII and short enough for the panel.
type Refusal struct{ Text string }

func (r *Refusal) Error() string { return r.Text }

// Bounds on what is kept in memory, and on the names that make nothing
// (mail, logs), as cpmove's.
const (
	// The settings file lists every mailbox, DNS record and scheduled task.
	maxInfo         = 8 << 20
	maxMetadataFile = 1 << 20
	// maxDirectives is for all the settings files of a person's own together.
	maxDirectives = 4 << 20
	maxDumps      = 1024
	maxParts      = 4096
	skippedRatio  = 20
	maxNameCost   = 1 << 30
	maxHomeCost   = 1 << 28
)

// Open reads a backup file of any of the four kinds, deciding from what is
// in it and never from its name: a Plesk backup is read here, anything else
// as cyberbackup.Open reads it. The model's Source says which it was.
//
// A Plesk file is read twice. The first time finds its settings file and
// what else it holds, so that a backup this server does not move is refused
// before anything of it is written, and the order of its parts does not
// matter.
func Open(ctx context.Context, r io.ReadSeeker, limits cpmove.Limits, sink cpmove.Sink, names cyberbackup.Names) (*cpmove.Archive, error) {
	if ctx == nil || r == nil || sink == nil || limits.MaxEntries <= 0 {
		return nil, cpmove.ErrInvalid
	}
	var first [4]byte
	if _, err := io.ReadFull(r, first[:]); err == nil && bytes.Equal(first[:], []byte("PK\x03\x04")) {
		return nil, &Refusal{"The file is a ZIP file. Backups made by Plesk on Windows are, and Sifruno does not move websites from Windows. If this is a backup that was packed again, unpack it and upload the file the old panel made."}
	}
	rewind := func() error {
		if _, err := r.Seek(0, io.SeekStart); err != nil {
			return cpmove.ErrIO
		}
		return nil
	}
	if err := rewind(); err != nil {
		return nil, err
	}
	plesk, err := is(ctx, r, limits)
	var refused *Refusal
	if errors.Is(err, cpmove.ErrCanceled) || errors.As(err, &refused) {
		return nil, err
	}
	// Any other trouble with the first entries is the reader's to name.
	if err := rewind(); err != nil {
		return nil, err
	}
	if !plesk {
		return cyberbackup.Open(ctx, r, limits, sink, names)
	}
	found, err := survey(ctx, r, limits)
	if err != nil {
		return nil, err
	}
	w, err := found.website(names)
	if err != nil {
		return nil, err
	}
	if err := rewind(); err != nil {
		return nil, err
	}
	return read(ctx, r, limits, sink, found, w)
}

var errSeen = errors.New("seen enough")

// part is the name of one of Plesk's own files in a backup (doc.go,
// [structure]): what it holds, when it was made, and since when for an
// incremental one; its kind, and which volume of a split one it is.
type part struct {
	what, made, since, kind, volume string
	size                            int64
}

var partName = regexp.MustCompile(`^backup_(.+?)_([0-9]{10})(?:_([0-9]{10}))?\.(xml|tar|tgz|tzst)([0-9]*)$`)

func partOf(base string) (part, bool) {
	m := partName.FindStringSubmatch(base)
	if m == nil {
		return part{}, false
	}
	return part{what: m[1], made: m[2], since: m[3], kind: m[4], volume: m[5]}, true
}

// owners are the folders a backup of a whole server, reseller or customer
// keeps each of its subscriptions in ([structure]).
var owners = []string{"resellers/", "clients/", "domains/"}

// subscription cuts the folders of owners off a name: what is left is the
// name inside one subscription's part of the backup.
func subscription(name string) string {
	for _, owner := range owners {
		if rest, ok := strings.CutPrefix(name, owner); ok {
			_, inside, below := strings.Cut(rest, "/")
			if !below {
				return ""
			}
			name = inside
		}
	}
	return name
}

// is says whether the archive starts as a Plesk backup does. It reads no
// further than the first entry that tells.
func is(ctx context.Context, r io.Reader, limits cpmove.Limits) (bool, error) {
	found, seen := false, 0
	_, err := cpmove.MembersTail(ctx, r, limits, func(name string, h *tar.Header, _ io.Reader) error {
		if seen++; seen > maxParts {
			return errSeen
		}
		if name == "." {
			return nil
		}
		inside := subscription(name)
		if inside == "" || h.Typeflag == tar.TypeDir && folderOnly(inside) {
			return nil
		}
		top, rest, below := strings.Cut(inside, "/")
		switch {
		case top == "httpdocs" && name == inside:
			// What a cPanel backup of an account named httpdocs has in it.
			if next, _, _ := strings.Cut(rest, "/"); next == "version" || next == "cp" || next == "homedir" {
				return errSeen
			}
			return &Refusal{"This is one part of a Plesk backup (the website's files alone), without its settings and databases. In Plesk, open the subscription's Backup & Restore, download the whole backup, and upload that file."}
		case top == ".discovered":
			found = true
		case top == "databases" || top == "sites":
			_, found = partOf(path.Base(inside))
		case !below:
			_, found = partOf(top)
			found = found || top == "archive-index" || top == "dump-header" || top == "dump-index"
		}
		return errSeen
	})
	if errors.Is(err, errSeen) {
		err = nil
	}
	return found, err
}

// folderOnly says that a folder's name alone does not tell Plesk from
// another panel: DirectAdmin has a folder domains too, and a cPanel backup
// starts with a folder of the account's name, which may be any.
func folderOnly(inside string) bool {
	top, rest, _ := strings.Cut(inside, "/")
	switch top {
	case "httpdocs":
		return rest == ""
	case "databases", "sites":
		return !strings.Contains(rest, "/")
	case "domains", "clients", "resellers":
		return true
	}
	return false
}

// contents is what the first read of a Plesk backup finds: its settings file
// and the names of its parts.
type contents struct {
	info []byte
	// base is the folder the settings file and its parts are in, "" or
	// ending in "/".
	base  string
	parts map[string]part
	// others counts the files that are none of Plesk's parts, and otherDates
	// the parts that carry another date than the settings file.
	others, otherDates int
}

// survey reads the backup once and keeps its settings file. It refuses what
// the names alone show that this server does not move.
func survey(ctx context.Context, r io.Reader, limits cpmove.Limits) (*contents, error) {
	c := &contents{parts: map[string]part{}}
	var infos []string
	entries, cost, older := 0, 0, false
	_, err := cpmove.MembersTail(ctx, r, limits, func(name string, h *tar.Header, body io.Reader) error {
		entries++
		if cost += cpmove.NameCost(name); entries > skippedRatio*limits.MaxEntries || cost > maxNameCost {
			return cpmove.ErrLimit
		}
		if h.Typeflag == tar.TypeDir || strings.HasPrefix(subscription(name), ".discovered/") {
			return nil
		}
		p, ok := partOf(path.Base(name))
		if !ok {
			c.others++
			return nil
		}
		if !isFile(h) {
			// Plesk's own files are files: a link would have another read.
			return cpmove.ErrArchive
		}
		if _, twice := c.parts[name]; twice {
			return cpmove.ErrArchive
		}
		if len(c.parts) >= maxParts {
			return cpmove.ErrLimit
		}
		p.size = h.Size
		c.parts[name] = p
		if p.kind != "xml" {
			return nil
		}
		if p.what != "info" {
			older = older || strings.HasSuffix(p.what, "_info")
			return nil
		}
		infos = append(infos, name)
		if len(infos) > 1 {
			return nil
		}
		if h.Size > maxInfo {
			return &Refusal{"The backup's settings file (" + clip(path.Base(name)) + ") is larger than 8 MiB, more than Sifruno reads. Move the website over SSH instead: Move a website here, Another Linux server."}
		}
		var err error
		c.info, err = readAll(h.Size, body)
		return err
	})
	if err != nil {
		return nil, err
	}
	for _, p := range c.parts {
		if p.since != "" {
			return nil, incremental()
		}
	}
	switch {
	case len(infos) == 0 && older:
		return nil, &Refusal{"The backup was made by an old Plesk, whose layout Sifruno does not read. Update Plesk on the old server and make the backup again, or move the website over SSH: Move a website here, Another Linux server."}
	case len(infos) == 0:
		return nil, &Refusal{"The backup holds no settings file (backup_info_DATE.xml), so it is not a whole Plesk backup. In Plesk, open the subscription's Backup & Restore, make a full backup, download it and upload that file unchanged."}
	case len(infos) > 1:
		if sameFolder(infos) {
			return nil, incremental()
		}
		return nil, whole()
	}
	c.base = strings.TrimSuffix(infos[0], path.Base(infos[0]))
	made, folders := c.parts[infos[0]].made, map[string]bool{}
	for name, p := range c.parts {
		if p.volume != "" {
			return nil, &Refusal{"The backup is split into volumes (" + clip(path.Base(name)) + "), which Sifruno does not join. In Plesk, make the backup again without splitting it, or move the website over SSH: Move a website here, Another Linux server."}
		}
		if p.made != made {
			c.otherDates++
		}
		if name == c.base+path.Base(name) && p.kind != "xml" && (p.what == "user-data" || p.what == "apache-files") {
			if folders[p.what] {
				return nil, &Refusal{"The backup holds the website's folder more than once (" + clip(path.Base(name)) + " and another), and nothing says which is the newest. In Plesk, make a new full backup and upload that file."}
			}
			folders[p.what] = true
		}
	}
	return c, nil
}

func incremental() error {
	return &Refusal{"This is an incremental backup: it holds only what changed since an earlier one. In Plesk, make a new full backup, download it and upload that file."}
}

func whole() error {
	return &Refusal{"This is a backup of a whole server or customer, with more than one website account in it. In Plesk, open the one subscription (Websites & Domains, Backup & Restore), make a full backup there, and upload that file. Move each subscription by itself."}
}

func sameFolder(names []string) bool {
	for _, n := range names[1:] {
		if path.Dir(n) != path.Dir(names[0]) {
			return false
		}
	}
	return true
}

func isFile(h *tar.Header) bool { return h.Typeflag == tar.TypeReg || h.Typeflag == tar.TypeRegA }

// readAll reads one small member whole; its size is the caller's to bound.
func readAll(size int64, body io.Reader) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(body, size))
	if err != nil {
		return nil, cpmove.Sanitize(err)
	}
	if int64(len(data)) != size {
		return nil, cpmove.ErrArchive
	}
	return data, nil
}

func clip(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c < 0x20 || c > 0x7e {
			b[i] = '?'
		}
	}
	if len(b) > 80 {
		return string(b[:77]) + "..."
	}
	return string(b)
}
