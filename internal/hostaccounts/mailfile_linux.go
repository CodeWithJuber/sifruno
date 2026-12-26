package hostaccounts

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/unix"
	"sifruno/internal/cpmove"
	"sifruno/internal/mailcopy"
)

// The disk's side of mailfile.go: a backup file's mail in the folder of its
// migration, and how a copy lists and fetches it from there, as rsync does
// from an old server (mailcopy_fetch_linux.go). It starts no program.
//
// The names below a mailbox are the archive's. They are clean and relative
// (cpmove.ReadMail), and every one is opened below a folder that is held open,
// without following a link. There is no symbolic one: only files and folders
// are made, and second names of files that were made here (Link).

const (
	mailFileFolder  = "mail"
	mailFileSummary = "mail.json"
	// maxMailFilePart bounds each of the small files: the summary has at most
	// cpsource.MaxMailboxes mailboxes, twice, the forwarders lead to at most
	// cpsource.MaxDestinations addresses, and cpmove bounds the shadow file.
	maxMailFilePart = 8 << 20
	// mailRoomEvery is after how many bytes the free space is looked at. A
	// file and a folder count mailEntryBytes besides, so that is after so many
	// of them too.
	mailRoomEvery  = 16 << 20
	mailEntryBytes = 4096
)

// SaveMailFile unpacks the mail of domain out of a backup file of size bytes
// while it arrives. Whatever goes wrong, the caller removes the folder.
func (m *migrator) SaveMailFile(ctx context.Context, id, domain string, size int64, body io.Reader) (mailFile, error) {
	if size <= 0 || size > maxArchiveBytes || m.e.prepare() != nil {
		return mailFile{}, ErrUnavailable
	}
	// Who uploads the next file right after Disconnect needs the room of the
	// one before.
	m.clearMail()
	d, err := m.newFolder(m.mail, m.prepareMail, id)
	if err != nil {
		return mailFile{}, err
	}
	defer d.Close()
	if unix.Mkdirat(int(d.Fd()), mailFileFolder, 0700) != nil {
		return mailFile{}, ErrUnavailable
	}
	top, err := openDirectoryAt(int(d.Fd()), mailFileFolder)
	if err != nil {
		return mailFile{}, ErrUnavailable
	}
	defer top.Close()
	avail, total, _, err := m.e.space(m.mail)
	if err != nil {
		return mailFile{}, ErrUnavailable
	}
	places, all, err := m.inodes(m.mail)
	if err != nil {
		return mailFile{}, ErrUnavailable
	}
	u := &mailUnpacker{m: m, top: top, free: roomLeft(avail, total), margin: freeMargin(total), places: places - min(places, inodeMargin(all)),
		folders: map[string]int{}, sizes: map[string]uint64{}, since: mailRoomEvery, buf: make([]byte, 256<<10)}
	defer u.close()
	limits := cpmove.DefaultLimits()
	limits.MaxArchiveBytes = size
	limits.MaxExpandedBytes = min(limits.MaxExpandedBytes, max(minArchiveExpanded, size*archiveRatio))
	from := &uploadReader{r: io.LimitReader(body, size)}
	mail, err := cpmove.ReadMail(ctx, &contextReader{ctx: ctx, r: from}, limits, cpmove.MailWanted{Domain: domain, Box: validMailboxName}, u)
	if err == nil {
		defer clear(mail.Shadow)
		err = u.room(mailRoomEvery)
	}
	switch full := (*MigrationError)(nil); {
	case err == nil:
	case errors.As(err, &full):
		return mailFile{}, err
	case ctx.Err() != nil, from.ended && from.n < size:
		return mailFile{}, errMailFileCut
	default:
		return mailFile{}, mailFileFailure(err)
	}
	forwards := readFileForwards(mail.Aliases, mail.DomainAliases, domain)
	file, err := unpackedMail(mail, len(forwards.Forwarders), domain)
	if err != nil {
		return mailFile{}, err
	}
	summary, err := json.Marshal(file)
	if err != nil || len(summary) > maxMailFilePart {
		return mailFile{}, ErrUnavailable
	}
	leads, err := json.Marshal(forwards)
	if err != nil || len(leads) > maxMailFilePart {
		return mailFile{}, ErrUnavailable
	}
	for name, data := range map[string][]byte{mailPartShadow: mail.Shadow, mailPartForwards: leads, mailFileSummary: summary} {
		if data == nil {
			continue
		}
		if err := putMailPart(d, name, data); err != nil {
			return mailFile{}, u.failed(err)
		}
	}
	// All of it, before there is a record that names it.
	if err := unix.Syncfs(int(d.Fd())); err != nil {
		return mailFile{}, u.failed(err)
	}
	return file, nil
}

// uploadReader counts what came and notes when no more does.
type uploadReader struct {
	r     io.Reader
	n     int64
	ended bool
}

func (u *uploadReader) Read(p []byte) (int, error) {
	n, err := u.r.Read(p)
	u.n += int64(n)
	u.ended = u.ended || err != nil
	return n, err
}

func putMailPart(d *os.File, name string, data []byte) error {
	fd, err := unix.Openat(int(d.Fd()), name, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0600)
	if err != nil {
		return err
	}
	f := os.NewFile(uintptr(fd), name)
	_, err = f.Write(data)
	return errors.Join(err, f.Close())
}

// missingMail is the mode of a message without its bytes, an empty file for its
// name alone. Those that are here have 0600.
const missingMail = 0400

// mailUnpacker writes the messages (cpmove.MailSink).
type mailUnpacker struct {
	m            *migrator
	top          *os.File
	free, margin uint64 // when it began
	places       uint64 // the same of files and folders
	at           string // the folder that a file was last put in, and its handle
	dir          *os.File
	made         int // folders, and of each mailbox
	folders      map[string]int
	sizes        map[string]uint64 // of each mailbox
	largest      uint64
	since        uint64 // what was written since the free space was looked at
	buf          []byte
}

func (u *mailUnpacker) close() {
	if u.dir != nil {
		u.dir.Close()
	}
}

func (u *mailUnpacker) Folder(box, name string) error { return u.enter(box + "/" + name) }

// enter makes the folder and holds it open. Each one that is new takes room:
// a small file can name very many, and no message has to be in them.
func (u *mailUnpacker) enter(name string) error {
	if name == u.at && u.dir != nil {
		return nil
	}
	u.close()
	u.dir, u.at = nil, ""
	dir, made, err := makeFolders(u.top, name, 0700)
	if err != nil {
		return u.failed(err)
	}
	u.dir, u.at = dir, name
	box, _, _ := strings.Cut(name, "/")
	u.made += made
	u.folders[box] += made
	switch {
	case u.folders[box] > maxBoxFolders:
		return errBoxFolders
	case u.made > maxFileFolders:
		return errFileFolders
	}
	return u.room(uint64(made) * mailEntryBytes)
}

func (u *mailUnpacker) File(box, name string, size int64, date time.Time, body io.Reader) error {
	file, err := u.place(box, name, size, body != nil)
	if err != nil {
		return err
	}
	return u.failed(putMessage(u.dir, file, 0600, size, date, body, u.buf))
}

// place enters the folder of a file that is to be made, and counts its size:
// whole says whether a copy fetches it.
func (u *mailUnpacker) place(box, name string, size int64, whole bool) (file string, err error) {
	folder, file := path.Split(box + "/" + name)
	if err := u.enter(strings.TrimSuffix(folder, "/")); err != nil {
		return "", err
	}
	if whole {
		u.sizes[box] += uint64(size)
		u.largest = max(u.largest, u.sizes[box])
	}
	return file, u.room(uint64(size) + mailEntryBytes)
}

// Missing makes the name of a message, for the listing that a copy makes.
func (u *mailUnpacker) Missing(box, name string, date time.Time) error {
	file, err := u.place(box, name, 0, false)
	if err != nil {
		return err
	}
	return u.failed(putMessage(u.dir, file, missingMail, 0, date, nil, u.buf))
}

// Size is that of a message that was made here with its bytes.
func (u *mailUnpacker) Size(box, name string) (int64, bool, error) {
	f, info, err := openBelow(u.top, box+"/"+name)
	switch {
	case err == nil:
		f.Close()
		return info.Size(), info.Mode().Perm() != missingMail, nil
	case errors.Is(err, unix.ENOENT), errors.Is(err, unix.ENOTDIR), errors.Is(err, unix.ENAMETOOLONG), err == ErrUnavailable:
		return 0, false, nil // nothing, or a folder
	}
	return 0, false, u.failed(err)
}

// Link gives a message its second name, in the same mailbox or in another one.
// That is one on the disk too, and not a copy: so a small file with many links
// to one large message fills no disk. No message here is written to once it is
// made, by either name: a copy only reads it (fetchOne). Its date is that of the
// file, so of both names, as it was on the old server. Its size counts each time
// all the same and for each mailbox (place), since the mail server keeps both.
//
// from is a message that is here (cpmove.MailSink). Its folder is opened part by
// part and held, and linkat takes the file in there, not what a link leads to.
func (u *mailUnpacker) Link(box, name, of, from string) error {
	folder, first := path.Split(of + "/" + from)
	at, _, err := makeFolders(u.top, strings.TrimSuffix(folder, "/"), 0700) // they are there
	if err != nil {
		return u.failed(err)
	}
	defer at.Close()
	f, info, err := openBelow(at, first)
	if err != nil {
		return u.failed(err)
	}
	defer f.Close()
	whole := mailcopy.KindOf(name) == mailcopy.KindMessage && info.Size() <= mailcopy.MaxMessageBytes
	file, err := u.place(box, name, info.Size(), whole)
	if err != nil {
		return err
	}
	if err = unix.Linkat(int(at.Fd()), first, int(u.dir.Fd()), file, 0); errors.Is(err, unix.EMLINK) {
		// A file has only so many names, 65,000 on ext4. This one becomes a
		// file of its own, without its bytes where File would not have them.
		var body io.Reader
		if whole {
			body = f
		}
		err = putMessage(u.dir, file, 0600, info.Size(), info.ModTime(), body, u.buf)
	}
	return u.failed(err)
}

// room looks at the free space now and then: what is left of it has to hold
// the largest mailbox once more, which a copy fetches a round at a time but
// the mail server keeps. A filesystem that takes only so many files and folders
// can be full of them while there is space.
func (u *mailUnpacker) room(more uint64) error {
	if u.since += more; u.since < mailRoomEvery {
		return nil
	}
	u.since = 0
	avail, total, _, err := u.m.e.space(u.m.mail)
	if err != nil {
		return ErrUnavailable
	}
	if roomLeft(avail, total) < u.largest+mailRoomEvery {
		return mailFileRoom(u.free, u.margin)
	}
	places, all, err := u.m.inodes(u.m.mail)
	if err != nil {
		return ErrUnavailable
	}
	if all > 0 && places < inodeMargin(all)+mailRoomEvery/mailEntryBytes {
		return mailFileInodes(u.places, inodeMargin(all))
	}
	return nil
}

// inodeMargin is how many files and folders always stay free, of the most that
// a filesystem can hold: as freeMargin is for its bytes.
func inodeMargin(all uint64) uint64 { return all / freeMarginPart }

// full is the error of a write that found no room: of which kind, only the
// filesystem knows.
func (u *mailUnpacker) full() error {
	if places, all, err := u.m.inodes(u.m.mail); err == nil && all > 0 && places == 0 {
		return mailFileInodes(u.places, inodeMargin(all))
	}
	return mailFileRoom(u.free, u.margin)
}

// failed says what a write's error means: no room, an archive that no cPanel
// made (the same name twice, a folder in a file), or anything else.
func (u *mailUnpacker) failed(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, unix.ENOSPC), errors.Is(err, unix.EDQUOT):
		return u.full()
	case errors.Is(err, unix.EEXIST), errors.Is(err, unix.ENOTDIR), errors.Is(err, unix.EISDIR), errors.Is(err, unix.ELOOP), errors.Is(err, unix.ENAMETOOLONG):
		return cpmove.ErrArchive
	}
	return ErrUnavailable
}

// makeFolders opens the folder name below top and makes what is missing of it,
// made folders.
func makeFolders(top *os.File, name string, mode uint32) (at *os.File, made int, err error) {
	at = top
	for part := range strings.SplitSeq(name, "/") {
		fd := -1
		mkdir := error(ErrInvalid)
		// Nobody passes these, and O_NOFOLLOW does not stop "..".
		if part != "" && part != "." && part != ".." {
			mkdir = unix.Mkdirat(int(at.Fd()), part, mode)
		}
		if err = mkdir; err == nil || errors.Is(err, unix.EEXIST) {
			fd, err = unix.Openat(int(at.Fd()), part, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
		}
		if mkdir == nil && err == nil {
			made++
			err = unix.Fchmod(fd, mode) // whatever the umask is
		}
		if at != top {
			at.Close()
		}
		if err != nil {
			if fd >= 0 {
				unix.Close(fd)
			}
			return nil, made, err
		}
		at = os.NewFile(uintptr(fd), part)
	}
	return at, made, nil
}

// putMessage writes one new file. Without a body it is empty and size long.
func putMessage(dir *os.File, name string, mode uint32, size int64, date time.Time, body io.Reader, buf []byte) error {
	fd, err := unix.Openat(int(dir.Fd()), name, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, mode)
	if err != nil {
		return err
	}
	f := os.NewFile(uintptr(fd), name)
	if err = unix.Fchmod(fd, mode); err == nil && body == nil {
		err = f.Truncate(size)
	} else if err == nil {
		_, err = io.CopyBuffer(struct{ io.Writer }{f}, body, buf)
	}
	if err = errors.Join(err, f.Close()); err != nil {
		// A name stands for a whole message, also after an error.
		_ = unix.Unlinkat(int(dir.Fd()), name, 0)
		return err
	}
	when, err := unix.TimeToTimespec(date)
	if err != nil {
		return err
	}
	return unix.UtimesNanoAt(int(dir.Fd()), name, []unix.Timespec{when, when}, unix.AT_SYMLINK_NOFOLLOW)
}

// newFolder makes the migration's folder in root, which prepare makes: root's
// and 0700.
func (m *migrator) newFolder(root string, prepare func() error, id string) (*os.File, error) {
	if !idPattern.MatchString(id) || prepare() != nil {
		return nil, ErrUnavailable
	}
	parent, err := openRootDir(root)
	if err != nil {
		return nil, ErrUnavailable
	}
	defer parent.Close()
	if unix.Mkdirat(int(parent.Fd()), id, 0700) != nil {
		return nil, ErrUnavailable
	}
	d, err := openDirectoryAt(int(parent.Fd()), id)
	if err != nil {
		return nil, ErrUnavailable
	}
	if m.e.chown(d, m.e.owner, m.e.owner) != nil || d.Chmod(0700) != nil {
		d.Close()
		return nil, ErrUnavailable
	}
	return d, nil
}

// mailForgotten begins the name of a folder of m.mail that was a migration's. No
// migration has such a name, so nothing in it is found any more.
const mailForgotten = ".forgotten-"

// forgetMail deletes what was unpacked for a migration, or the backup file of a
// website's. That file, or the hashes of the passwords and the forwarders, are
// gone when it returns. Half a million messages
// take a minute and more, for which its callers would hold migrateMu, so the
// rest gets another name and is deleted beside them. A try that failed can be
// made again.
func (m *migrator) forgetMail(id string) error {
	forgotten := filepath.Join(m.mail, mailForgotten+id)
	if err := os.Rename(filepath.Join(m.mail, id), forgotten); errors.Is(err, fs.ErrNotExist) {
		if _, err = os.Lstat(forgotten); errors.Is(err, fs.ErrNotExist) {
			return nil
		}
	} else if err != nil {
		return err
	}
	if err := forgetSecrets(forgotten); err != nil {
		return err
	}
	m.Clear()
	return nil
}

func forgetSecrets(folder string) error {
	return errors.Join(os.RemoveAll(filepath.Join(folder, archiveName)), os.RemoveAll(filepath.Join(folder, mailPartShadow)), os.RemoveAll(filepath.Join(folder, mailPartForwards)))
}

func (m *migrator) Clear() { go m.clearMail() }

// clearMail deletes the mail that was forgotten. Whoever comes while another
// does waits for that, and finds nothing left.
func (m *migrator) clearMail() {
	m.clearing.Lock()
	defer m.clearing.Unlock()
	entries, err := os.ReadDir(m.mail)
	if errors.Is(err, fs.ErrNotExist) {
		return
	}
	for _, e := range entries {
		if folder := filepath.Join(m.mail, e.Name()); strings.HasPrefix(e.Name(), mailForgotten) {
			err = errors.Join(err, forgetSecrets(folder), os.RemoveAll(folder))
		}
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "sifruno broker: mail out of a backup file that is not needed any more could not be deleted yet; the next sweep tries again")
	}
}

// ReadMailFile reads what SaveMailFile noted of the mail. A migration whose
// folder is gone has ended: it goes before the record of it does, and a state
// that was put back can name one that is long gone (sweepMigrations).
func (m *migrator) ReadMailFile(rec migrationRecord) (file mailFile, err error) {
	if idPattern.MatchString(rec.ID) {
		if _, err := os.Lstat(filepath.Join(m.mail, rec.ID)); errors.Is(err, fs.ErrNotExist) {
			return mailFile{}, ErrMailMoveEnded
		}
	}
	raw, err := m.mailPart(rec, mailFileSummary, maxMailFilePart)
	if err != nil || json.Unmarshal(raw, &file) != nil || file.User != rec.MailFile.User {
		return mailFile{}, ErrUnavailable
	}
	return file, nil
}

// MailFilePart reads one of the small files, nil when the backup had none.
func (m *migrator) MailFilePart(rec migrationRecord, part string) ([]byte, error) {
	raw, err := m.mailPart(rec, part, maxMailFilePart)
	if errors.Is(err, unix.ENOENT) {
		return nil, nil
	}
	if err != nil {
		return nil, ErrUnavailable
	}
	return raw, nil
}

func (m *migrator) mailPart(rec migrationRecord, name string, most int64) ([]byte, error) {
	if rec.Via != ViaMailFile {
		return nil, ErrInvalid
	}
	d, err := m.folderIn(m.mail, m.prepareMail, rec.ID)
	if err != nil {
		return nil, err
	}
	defer d.Close()
	f, info, err := openBelow(d, name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if info.Size() > most {
		return nil, ErrUnavailable
	}
	raw := make([]byte, info.Size())
	if _, err = io.ReadFull(f, raw); err != nil {
		return nil, ErrUnavailable
	}
	return raw, nil
}

// openBelow opens a regular file below dir, by a path that leads through
// folders alone.
func openBelow(dir *os.File, name string) (*os.File, fs.FileInfo, error) {
	fd, err := unix.Openat2(int(dir.Fd()), name, &unix.OpenHow{Flags: unix.O_RDONLY | unix.O_CLOEXEC | unix.O_NONBLOCK, Resolve: unix.RESOLVE_BENEATH | unix.RESOLVE_NO_SYMLINKS | unix.RESOLVE_NO_MAGICLINKS})
	if err != nil {
		return nil, nil, err
	}
	f := os.NewFile(uintptr(fd), name)
	info, err := f.Stat()
	if err == nil && !info.Mode().IsRegular() {
		err = ErrUnavailable
	}
	if err != nil {
		f.Close()
		return nil, nil, err
	}
	return f, info, nil
}

// unpackedBox opens a mailbox's folder.
func (m *migrator) unpackedBox(rec migrationRecord, o oldMailbox) (*os.File, error) {
	if !validMailboxName(o.name) || o.domain != rec.MailFile.Domain {
		return nil, ErrInvalid
	}
	d, err := m.folderIn(m.mail, m.prepareMail, rec.ID)
	if err != nil {
		return nil, err
	}
	defer d.Close()
	top, err := openDirectoryAt(int(d.Fd()), mailFileFolder)
	if err != nil {
		return nil, ErrUnavailable
	}
	defer top.Close()
	box, err := openDirectoryAt(int(top.Fd()), o.name)
	if err != nil {
		return nil, ErrUnavailable
	}
	return box, nil
}

// listUnpacked is ListMail for a backup file: the same lines, from the disk.
// One with fewer messages than were unpacked is none: the migration is ending.
func (m *migrator) listUnpacked(ctx context.Context, rec migrationRecord, o oldMailbox, list io.Writer, limit time.Duration) error {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	box, err := m.unpackedBox(rec, o)
	if err != nil {
		return err
	}
	defer box.Close()
	file, err := m.ReadMailFile(rec)
	if err != nil {
		return ErrUnavailable
	}
	capped := &cappedWriter{w: list, max: mailcopy.MaxListBytes}
	w := bufio.NewWriterSize(capped, 64<<10)
	err = mailcopy.WriteListed(w, mailcopy.ListedFolder, 0, time.Unix(0, 0), ".")
	messages := 0
	if err == nil {
		messages, err = listBelow(ctx, box, "", w)
	}
	if err == nil {
		err = w.Flush()
	}
	if err == nil && messages != min(file.box(o.name).Messages, mailcopy.MaxMessages+1) {
		err = ErrUnavailable
	}
	switch {
	case capped.over:
		return errMailTooLong
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return errMailTime
	case err != nil:
		return ErrUnavailable
	}
	return nil
}

// listBelow lists what is in dir, and says how many messages.
func listBelow(ctx context.Context, dir *os.File, below string, w io.Writer) (messages int, err error) {
	for {
		if ctx.Err() != nil {
			return 0, ctx.Err()
		}
		names, err := dir.Readdirnames(1024)
		if err == io.EOF {
			return messages, nil
		}
		if err != nil {
			return 0, err
		}
		for _, name := range names {
			var st unix.Stat_t
			if err := unix.Fstatat(int(dir.Fd()), name, &st, unix.AT_SYMLINK_NOFOLLOW); err != nil {
				return 0, err
			}
			what := mailcopy.ListedFile
			switch {
			case st.Mode&unix.S_IFMT == unix.S_IFDIR:
				what = mailcopy.ListedFolder
			case st.Mode&0777 == missingMail:
				what = mailcopy.ListedMissing
			}
			if err := mailcopy.WriteListed(w, what, st.Size, time.Unix(st.Mtim.Unix()), below+name); err != nil {
				return 0, err
			}
			if what != mailcopy.ListedFolder {
				if kind := mailcopy.KindOf(below + name); kind == mailcopy.KindMessage || kind == mailcopy.KindOdd {
					messages++
				}
				continue
			}
			sub, err := openDirectoryAt(int(dir.Fd()), name)
			if err != nil {
				return 0, err
			}
			n, err := listBelow(ctx, sub, below+name+"/", w)
			sub.Close()
			if err != nil {
				return 0, err
			}
			messages += n
		}
	}
}

// fetchUnpacked is FetchMail for a backup file. The files are copies, since
// the program that reads them has no rights: what it gets is readable for all
// in the round's folder, and stays root's alone where it was unpacked.
func (m *migrator) fetchUnpacked(ctx context.Context, rec migrationRecord, o oldMailbox, round, dest string, limit time.Duration) error {
	if !mailCopyStagePattern.MatchString(round) || !mailCopyStagePattern.MatchString(dest) {
		return ErrInvalid
	}
	limited, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	box, err := m.unpackedBox(rec, o)
	if err != nil {
		return err
	}
	defer box.Close()
	files, err := openRootDir(dest)
	if err != nil {
		return ErrUnavailable
	}
	defer files.Close()
	names, err := openRound(round)
	if err != nil {
		return ErrUnavailable
	}
	defer names.Close()
	r, buf := bufio.NewReaderSize(names, mailcopy.MaxPathBytes+1), make([]byte, 256<<10)
	for {
		name, err := r.ReadSlice(0)
		if err == io.EOF && len(name) == 0 {
			return nil
		}
		if err != nil {
			return ErrUnavailable
		}
		if ctx.Err() != nil {
			return ErrUnavailable
		}
		if limited.Err() != nil {
			return errMailTime
		}
		if err = fetchOne(box, files, string(name[:len(name)-1]), buf); errors.Is(err, unix.ENOSPC) || errors.Is(err, unix.EDQUOT) {
			return errMailRoom
		} else if err != nil {
			return ErrUnavailable
		}
	}
}

func openRound(round string) (*os.File, error) {
	dir, err := openRootDir(filepath.Dir(round))
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	f, _, err := openBelow(dir, filepath.Base(round))
	return f, err
}

// fetchOne copies one file of the round. One that is not there, or larger than
// the mail server takes, brings nothing, as with rsync.
func fetchOne(box, files *os.File, name string, buf []byte) error {
	if !mailcopy.RoundName(name) {
		return ErrInvalid
	}
	f, info, err := openBelow(box, name)
	if errors.Is(err, unix.ENOENT) {
		return nil
	}
	if err != nil {
		return err
	}
	defer f.Close()
	if info.Size() > mailcopy.MaxMessageBytes {
		return nil
	}
	folder, file := path.Split(name)
	at := files
	if folder != "" {
		if at, _, err = makeFolders(files, strings.TrimSuffix(folder, "/"), 0755); err != nil {
			return err
		}
		defer at.Close()
	}
	return putMessage(at, file, 0644, info.Size(), info.ModTime(), f, buf)
}
