//go:build linux

package hostaccounts

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

// InstallCronRun makes cronRunPath the file this broker knows: root's 0644,
// replaced whole, so that a job which starts meanwhile reads the old one or
// the new one. Its folder must be root's along its whole path. Root writes
// it and never runs it.
func (n *linuxSystem) InstallCronRun() error {
	if n.cronRunInstalled() {
		return nil
	}
	if authority(filepath.Dir(n.cronRun)) != nil {
		return ErrUnavailable
	}
	dir, e := openRootDir(filepath.Dir(n.cronRun))
	if e != nil {
		return ErrUnavailable
	}
	defer dir.Close()
	return writeAt(dir, filepath.Base(n.cronRun), cronRunScript, fileMeta{uid: 0, gid: 0, mode: 0644})
}

func (n *linuxSystem) cronRunInstalled() bool { return n.cronRunSince() > 0 }

// cronRunSince is when the file this broker knows came to its place, by the
// time the kernel keeps for its inode, or 0 when it is not there. A release
// put back with its folder brings the file as a copy, so that time is new
// where the copied one is not.
func (n *linuxSystem) cronRunSince() int64 {
	if authority(filepath.Dir(n.cronRun)) != nil {
		return 0
	}
	dir, e := openRootDir(filepath.Dir(n.cronRun))
	if e != nil {
		return 0
	}
	defer dir.Close()
	name := filepath.Base(n.cronRun)
	b, m, ok, e := readAt(dir, name)
	var st unix.Stat_t
	if e != nil || !ok || !bytes.Equal(b, cronRunScript) || m != (fileMeta{uid: 0, gid: 0, mode: 0644}) ||
		unix.Fstatat(int(dir.Fd()), name, &st, unix.AT_SYMLINK_NOFOLLOW) != nil {
		return 0
	}
	return st.Ctim.Sec
}

func (n *linuxSystem) CronRecords(a Account, names []string) ([]cronRecord, int64) {
	out, since := make([]cronRecord, len(names)), n.cronRunSince()
	if since == 0 || !validUsername(a.Username) || a.UID < firstAccountID || a.UID > lastAccountID || authority(n.opts.HomesDir) != nil {
		return out, since
	}
	homes, e := openRootDir(n.opts.HomesDir)
	if e != nil {
		return out, since
	}
	defer homes.Close()
	readCronRecords(homes, a.Username, a.UID, names, out)
	return out, since
}

// readCronRecords reads homes/<username>/.sifruno-cron. The account's user
// owns that folder and may have put anything there, and change it while it
// is read, so each step is opened beneath the one before with no link
// followed and no other filesystem entered, without waiting (a FIFO, a
// lease), and a file must be regular, the account's own and of one link; no
// more than maxCronRecord bytes of it are read.
func readCronRecords(homes *os.File, username string, uid int, names []string, out []cronRecord) {
	fd, e := openBeneath(homes, username+"/"+cronRunsFolder, unix.O_DIRECTORY)
	if e != nil {
		return
	}
	dir := os.NewFile(uintptr(fd), cronRunsFolder)
	defer dir.Close()
	for i, name := range names {
		out[i] = cronRecord{Mark: readCronFile(dir, name+".run", uid), End: readCronFile(dir, name+".end", uid)}
		if pid, started, ok := cronMark(out[i].Mark); ok {
			out[i].Alive = cronRunning(pid, uid, started)
		}
	}
}

func openBeneath(dir *os.File, path string, flags uint64) (int, error) {
	return unix.Openat2(int(dir.Fd()), path, &unix.OpenHow{
		Flags:   flags | unix.O_RDONLY | unix.O_NOFOLLOW | unix.O_NONBLOCK | unix.O_NOCTTY | unix.O_CLOEXEC,
		Resolve: unix.RESOLVE_BENEATH | unix.RESOLVE_NO_SYMLINKS | unix.RESOLVE_NO_MAGICLINKS | unix.RESOLVE_NO_XDEV,
	})
}

func readCronFile(dir *os.File, name string, uid int) []byte {
	fd, e := openBeneath(dir, name, 0)
	if e != nil {
		return nil
	}
	f := os.NewFile(uintptr(fd), name)
	defer f.Close()
	var st unix.Stat_t
	if unix.Fstat(fd, &st) != nil || st.Mode&unix.S_IFMT != unix.S_IFREG || st.Nlink != 1 || int(st.Uid) != uid {
		return nil
	}
	b, e := io.ReadAll(io.LimitReader(f, maxCronRecord))
	if e != nil {
		return nil
	}
	return b
}

// cronRunning reports whether the process a mark names is the run that wrote
// it: the account's own, and started when the mark says. A process that took
// the number later started later. /proc/<pid>/status and stat are read, and
// not its command line, which is in the process's own memory and so can be
// made to wait.
func cronRunning(pid, uid int, started int64) bool {
	proc := "/proc/" + strconv.Itoa(pid)
	status, e := readProcStatus(proc + "/status")
	if e != nil {
		return false
	}
	ids, ok := statusUIDs(status)
	if !ok || int(ids[0]) != uid {
		return false
	}
	stat, e := readProcStatus(proc + "/stat")
	if e != nil {
		return false
	}
	age, ok := processAge(stat)
	if !ok {
		return false
	}
	// The start as the clock reads now. It is off by what the clock was set
	// since, and by the time the shell took to reach its mark.
	at := time.Now().Add(-age).Unix()
	return at-started < 60 && started-at < 60
}

// processAge is how long ago the process of a /proc/<pid>/stat started:
// field 22 counts clock ticks, 100 a second on every Linux this runs on,
// since the boot. The name in field 2 may hold spaces and brackets, so the
// fields are counted from its last closing bracket.
func processAge(stat []byte) (time.Duration, bool) {
	i := bytes.LastIndexByte(stat, ')')
	if i < 0 {
		return 0, false
	}
	fields := strings.Fields(string(stat[i+1:]))
	if len(fields) < 20 {
		return 0, false
	}
	ticks, e := strconv.ParseInt(fields[19], 10, 64)
	var now unix.Timespec
	if e != nil || unix.ClockGettime(unix.CLOCK_BOOTTIME, &now) != nil {
		return 0, false
	}
	return time.Duration(now.Nano()) - time.Duration(ticks)*10*time.Millisecond, true
}

// installCronRunAtStart renews the file for the crontabs that name it.
func (n *linuxSystem) installCronRunAtStart() {
	if n.InstallCronRun() != nil {
		fmt.Fprintln(os.Stderr, "sifruno broker: "+cronRunPath+" could not be written at start; cron jobs run, and how they end is not kept until it can")
	}
}
