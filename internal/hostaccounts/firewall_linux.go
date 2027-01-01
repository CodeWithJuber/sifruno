package hostaccounts

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
	"sifruno/internal/olsweb"
)

// firewallSystem is the web application firewall's side of the server:
// nothing without the web operation and --waf (WebOptions.Firewall).
func (n *linuxSystem) firewallSystem() firewallSystem {
	if n.webUser == "" || !n.offersFirewall {
		return nil
	}
	return n
}

// SetFirewall is the server setting the next render gives olsweb.
func (n *linuxSystem) SetFirewall(w *olsweb.WAF) {
	n.wafMu.Lock()
	defer n.wafMu.Unlock()
	if w != nil {
		copied := *w
		w = &copied
	}
	n.waf = w
}

func (n *linuxSystem) firewallSetting() *olsweb.WAF {
	n.wafMu.Lock()
	defer n.wafMu.Unlock()
	if n.waf == nil {
		return nil
	}
	copied := *n.waf
	return &copied
}

// firewallFiles are the files OpenLiteSpeed loads for the firewall besides
// the rules folder: the module, the base file, the rule set's setup and
// the WordPress exclusion plugin's files the base file includes. The
// versions are those install.sh pins and sifruno-waf.conf names.
var firewallFiles = []string{
	firewallModule,
	olsweb.WAFConfigFile,
	firewallRuleSet + "/crs-setup.conf",
	olsweb.WAFRoot + "/wordpress-rule-exclusions-plugin-1.2.0/plugins/wordpress-rule-exclusions-config.conf",
	olsweb.WAFRoot + "/wordpress-rule-exclusions-plugin-1.2.0/plugins/wordpress-rule-exclusions-before.conf",
}

const (
	firewallRuleSet = olsweb.WAFRoot + "/coreruleset-4.32.0"
	// firewallRules is the rule set's rules folder; CRS 4.32.0 has 27
	// .conf files there, and the first and the blocking one must be there.
	firewallRules     = firewallRuleSet + "/rules"
	minFirewallRules  = 20
	firewallFirstRule = "REQUEST-901-INITIALIZATION.conf"
	firewallBlockRule = "REQUEST-949-BLOCKING-EVALUATION.conf"
)

// FirewallReady says whether the module, the base file and the rule set are
// on the server, each root's own and changed by root alone: OpenLiteSpeed
// loads them as root. Every file in the rules folder is checked; their
// bytes are not (install.sh checks them against its pinned list on every
// run), and the config test reads them.
func (n *linuxSystem) FirewallReady() error {
	for _, p := range firewallFiles {
		if _, e := trustedFile(p, false); e != nil {
			return ErrFirewallMissing
		}
	}
	if authority(firewallRules) != nil {
		return ErrFirewallMissing
	}
	entries, e := os.ReadDir(firewallRules)
	if e != nil || len(entries) > 1000 {
		return ErrFirewallMissing
	}
	rules, first, block := 0, false, false
	for _, entry := range entries {
		if _, e := trustedFile(filepath.Join(firewallRules, entry.Name()), false); e != nil {
			return ErrFirewallMissing
		}
		if strings.HasSuffix(entry.Name(), ".conf") {
			rules++
		}
		first = first || entry.Name() == firewallFirstRule
		block = block || entry.Name() == firewallBlockRule
	}
	if rules < minFirewallRules || !first || !block {
		return ErrFirewallMissing
	}
	return nil
}

// firewallLogFolder opens the audit log's folder: it and every folder above
// it root's and changed by root alone.
func firewallLogFolder() (*os.File, error) {
	if authority(firewallLogDir) != nil {
		return nil, ErrUnavailable
	}
	dir, e := openRootDir(firewallLogDir)
	if e != nil {
		return nil, ErrUnavailable
	}
	if uid, _, mode, e := ownerOfHandle(dir); e != nil || uid != 0 || mode&0022 != 0 {
		dir.Close()
		return nil, ErrUnavailable
	}
	return dir, nil
}

// openFirewallLog opens name in the log's folder without following a link:
// root's own regular file, changed by root alone. A file not there is nil
// without an error.
func openFirewallLog(dir *os.File, name string, flags int) (*os.File, *unix.Stat_t, error) {
	fd, e := unix.Openat(int(dir.Fd()), name, flags|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if e == unix.ENOENT {
		return nil, nil, nil
	}
	if e != nil {
		return nil, nil, ErrUnavailable
	}
	f := os.NewFile(uintptr(fd), name)
	var st unix.Stat_t
	if e := unix.Fstat(fd, &st); e != nil || st.Mode&unix.S_IFMT != unix.S_IFREG || st.Uid != 0 || st.Mode&0022 != 0 {
		f.Close()
		return nil, nil, ErrUnavailable
	}
	return f, &st, nil
}

// firewallMarkAt: f holds at's mark just before at's offset.
func firewallMarkAt(f *os.File, size int64, at firewallLogPos) bool {
	if size < at.Offset {
		return false
	}
	if len(at.Mark) == 0 {
		return true
	}
	got := make([]byte, len(at.Mark))
	n, e := f.ReadAt(got, at.Offset-int64(len(at.Mark)))
	return (e == nil || e == io.EOF) && n == len(got) && bytes.Equal(got, at.Mark)
}

func readFirewallLog(f *os.File, from, to int64) ([]byte, error) {
	buf := make([]byte, to-from)
	n, e := f.ReadAt(buf, from)
	if e != nil && e != io.EOF {
		return nil, ErrUnavailable
	}
	return buf[:n], nil
}

// FirewallLogSince reads what the audit log gained after from, at most
// limit bytes: the rest of the file read last, from audit.log.1 when the
// log was rotated since, then the log from its start. A first read (from
// is zero), or a backlog longer than limit, reads the last limit bytes;
// skipped says part of the log was not read. A log not there yet is
// empty: the firewall has matched nothing since it was installed.
func (n *linuxSystem) FirewallLogSince(from firewallLogPos, limit int64) ([]byte, firewallLogPos, bool, error) {
	dir, err := firewallLogFolder()
	if err != nil {
		return nil, from, false, err
	}
	defer dir.Close()
	return firewallLogSinceAt(dir, from, limit)
}

func firewallLogSinceAt(dir *os.File, from firewallLogPos, limit int64) ([]byte, firewallLogPos, bool, error) {
	cur, st, err := openFirewallLog(dir, "audit.log", unix.O_RDONLY)
	if err != nil {
		return nil, from, false, err
	}
	var next firewallLogPos
	var size int64
	if cur != nil {
		defer cur.Close()
		next.Dev, next.Ino, size = uint64(st.Dev), st.Ino, st.Size
	}
	same := cur != nil && from.Offset > 0 && next.Dev == from.Dev && next.Ino == from.Ino && firewallMarkAt(cur, size, from)
	var out []byte
	skipped := false
	if !same && from.Offset > 0 {
		old, ost, err := openFirewallLog(dir, "audit.log.1", unix.O_RDONLY)
		switch {
		case err != nil:
			return nil, from, false, err
		case old == nil:
			skipped = true
		default:
			if firewallMarkAt(old, ost.Size, from) {
				end := min(ost.Size, from.Offset+limit)
				skipped = end < ost.Size
				if out, err = readFirewallLog(old, from.Offset, end); err != nil {
					old.Close()
					return nil, from, false, err
				}
			} else {
				skipped = true
			}
			old.Close()
		}
	}
	if cur == nil {
		return out, next, skipped, nil
	}
	start := int64(0)
	if same {
		start = from.Offset
	}
	if room := limit - int64(len(out)); size-start > room {
		start, skipped = size-max(room, 0), true
	}
	got, err := readFirewallLog(cur, start, size)
	if err != nil {
		return nil, from, false, err
	}
	out = append(out, got...)
	next.Offset = start + int64(len(got))
	markFrom := max(next.Offset-firewallMark, 0)
	if next.Mark, err = readFirewallLog(cur, markFrom, next.Offset); err != nil {
		return nil, from, false, err
	}
	return out, next, skipped, nil
}

// FirewallLogRotate copies the audit log to audit.log.1 and empties it in
// place, while it is still the file at names: OpenLiteSpeed keeps it open
// for appending. A record written between the copy and the emptying is
// lost. It is the broker's fixed job, with no input but the file it read.
func (n *linuxSystem) FirewallLogRotate(at firewallLogPos) error {
	dir, err := firewallLogFolder()
	if err != nil {
		return err
	}
	defer dir.Close()
	return firewallLogRotateAt(dir, at)
}

func firewallLogRotateAt(dir *os.File, at firewallLogPos) error {
	cur, st, err := openFirewallLog(dir, "audit.log", unix.O_RDWR)
	if err != nil || cur == nil {
		return ErrUnavailable
	}
	defer cur.Close()
	if uint64(st.Dev) != at.Dev || st.Ino != at.Ino {
		return ErrUnavailable
	}
	d := int(dir.Fd())
	if e := unix.Unlinkat(d, "audit.log.1.new", 0); e != nil && e != unix.ENOENT {
		return ErrUnavailable
	}
	fd, e := unix.Openat(d, "audit.log.1.new", unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0600)
	if e != nil {
		return ErrUnavailable
	}
	copied := os.NewFile(uintptr(fd), "audit.log.1.new")
	_, e = io.Copy(copied, io.NewSectionReader(cur, 0, 1<<62))
	if e == nil {
		e = copied.Sync()
	}
	if ce := copied.Close(); e == nil {
		e = ce
	}
	if e == nil {
		e = unix.Renameat(d, "audit.log.1.new", d, "audit.log.1")
	}
	if e != nil {
		_ = unix.Unlinkat(d, "audit.log.1.new", 0)
		return ErrUnavailable
	}
	if e := cur.Truncate(0); e != nil {
		return ErrUnavailable
	}
	return nil
}
