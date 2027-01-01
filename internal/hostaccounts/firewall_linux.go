package hostaccounts

import (
	"io"
	"os"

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

// FirewallReady says whether the module and the rule set's config are on
// the server, each root's own and changed by root alone: OpenLiteSpeed
// loads both as root. It does not read the rule set's own files, which
// the config names; the config test does.
func (n *linuxSystem) FirewallReady() error {
	for _, p := range []string{firewallModule, olsweb.WAFConfigFile} {
		if _, e := trustedFile(p, false); e != nil {
			return ErrFirewallMissing
		}
	}
	return nil
}

// FirewallLog reads at most the last maxFirewallLogBytes of the audit log,
// and whether it is longer. The folder and every folder above it must be
// root's and changed by root alone, and the file root's own regular file,
// opened without following a link. A log not there yet is empty: the
// firewall has matched nothing since it was installed or rotated.
func (n *linuxSystem) FirewallLog() ([]byte, bool, error) {
	if authority(firewallLogDir) != nil {
		return nil, false, ErrUnavailable
	}
	dir, e := openRootDir(firewallLogDir)
	if e != nil {
		return nil, false, ErrUnavailable
	}
	defer dir.Close()
	if uid, _, mode, e := ownerOfHandle(dir); e != nil || uid != 0 || mode&0022 != 0 {
		return nil, false, ErrUnavailable
	}
	fd, e := unix.Openat(int(dir.Fd()), "audit.log", unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if e == unix.ENOENT {
		return []byte{}, false, nil
	}
	if e != nil {
		return nil, false, ErrUnavailable
	}
	f := os.NewFile(uintptr(fd), "audit.log")
	defer f.Close()
	info, e := f.Stat()
	if e != nil || !info.Mode().IsRegular() {
		return nil, false, ErrUnavailable
	}
	if uid, _, mode, e := ownerOfHandle(f); e != nil || uid != 0 || mode&0022 != 0 {
		return nil, false, ErrUnavailable
	}
	size := info.Size()
	start := max(size-maxFirewallLogBytes, 0)
	buf := make([]byte, size-start)
	got, e := f.ReadAt(buf, start)
	if e != nil && e != io.EOF {
		return nil, false, ErrUnavailable
	}
	return buf[:got], start > 0, nil
}
