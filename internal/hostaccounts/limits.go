package hostaccounts

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
)

// AccountLimits bound what all of an account's processes may use together,
// wherever they start: an SFTP session, a cron job, the site's PHP. The
// broker writes them as a systemd drop-in for the account's user slice,
// /etc/systemd/system/user-<uid>.slice.d/50-sifruno-limits.conf, and renders
// the memory and process numbers into the site's lsphp app (see webSites).
// The installer's pam_limits file bounds nproc for every account UID too
// (README, Resource limits).
type AccountLimits struct {
	// Processes is the slice's TasksMax: tasks (each thread counts) of the
	// whole account. The site's lsphp app gets it as procHardLimit, raised to
	// the floor OpenLiteSpeed keeps (olsweb.ProcessFloor).
	Processes int `json:"processes"`
	// MemoryMiB is the slice's MemoryMax: memory of the whole account, page
	// cache included; past it the kernel's OOM killer acts inside the slice.
	// The lsphp app gets it as memHardLimit (RLIMIT_AS of each process).
	MemoryMiB int `json:"memory_mib"`
	// CPUPercent is the slice's CPUQuota: 100 is one CPU's full time.
	CPUPercent int `json:"cpu_percent"`
	// IOMiBPerSecond is the slice's IOReadBandwidthMax and
	// IOWriteBandwidthMax: MiB a second the whole account may read from a
	// disk, and as many it may write (see renderSliceLimits for which disks).
	// IOPS is its IOReadIOPSMax and IOWriteIOPSMax, reads a second and as
	// many writes: many small requests keep a disk busy at little bandwidth.
	//
	// Both came after the three above and are left out of the JSON when
	// zero, which reads "not said": an account recorded before them has the
	// defaults, and a plan change that leaves them out keeps the account's
	// (withIO). So a panel and a broker of the two releases understand each
	// other during an update.
	IOMiBPerSecond int `json:"io_mib_per_second,omitempty"`
	IOPS           int `json:"iops,omitempty"`
}

// DefaultLimits are a new account's limits, and those of an account made
// before limits were recorded. They suit one server with a few hundred to
// two thousand small sites: a small PHP site runs about five tasks (lsphp
// and its 4 children), an SFTP session two or three, WP-CLI one or two, so
// 100 tasks leave room for bursts while a fork loop stops early; 1 GiB
// holds 4 PHP workers at PHP's usual 128 MiB memory_limit, the opcache and
// page cache; one CPU keeps one busy site from taking a many-core server.
// The site's files mostly come from the page cache, so 50 MiB and 2000
// operations a second are felt only by a copy, a scan or an import, which
// they slow down instead of letting it fill the disk's queue for everyone.
// They are caps, not reservations: the sum may exceed the server.
var DefaultLimits = AccountLimits{Processes: 100, MemoryMiB: 1024, CPUPercent: 100, IOMiBPerSecond: 50, IOPS: 2000}

// Bounds a plan's limits must stay within. The lowest process count still
// runs a site's PHP, an SFTP session and WP-CLI at once; the memory bounds
// are those olsweb accepts for an lsphp app; 1 MiB and 100 operations a
// second still serve a small site, slowly when its files are not cached, and
// the highest disk limits are above what one NVMe disk does.
const (
	minLimitProcesses  = 32
	maxLimitProcesses  = 4096
	minLimitMemoryMiB  = 256
	maxLimitMemoryMiB  = 65536
	minLimitCPUPercent = 10
	maxLimitCPUPercent = 6400
	minLimitIOMiB      = 1
	maxLimitIOMiB      = 10240
	minLimitIOPS       = 100
	maxLimitIOPS       = 1000000
)

// limitsDropIn is the broker's file in an account's slice drop-in directory.
// systemd parses every drop-in of user-<uid>.slice by file name, so 50-
// comes after the vendor's user-.slice.d/10-defaults.conf (TasksMax=33%).
const limitsDropIn = "50-sifruno-limits.conf"

func (l AccountLimits) given() bool { return l != AccountLimits{} }

// withIO is l with each disk limit it does not say taken from from.
func (l AccountLimits) withIO(from AccountLimits) AccountLimits {
	if l.IOMiBPerSecond == 0 {
		l.IOMiBPerSecond = from.IOMiBPerSecond
	}
	if l.IOPS == 0 {
		l.IOPS = from.IOPS
	}
	return l
}

func validLimits(l AccountLimits) bool {
	return l.Processes >= minLimitProcesses && l.Processes <= maxLimitProcesses &&
		l.MemoryMiB >= minLimitMemoryMiB && l.MemoryMiB <= maxLimitMemoryMiB &&
		l.CPUPercent >= minLimitCPUPercent && l.CPUPercent <= maxLimitCPUPercent &&
		l.IOMiBPerSecond >= minLimitIOMiB && l.IOMiBPerSecond <= maxLimitIOMiB &&
		l.IOPS >= minLimitIOPS && l.IOPS <= maxLimitIOPS
}

// validGivenLimits is validLimits for limits as a plan change or a stored
// record gives them, whose disk limits may be left out.
func validGivenLimits(l AccountLimits) bool { return validLimits(l.withIO(DefaultLimits)) }

// decodeLimits reads a plan change's limits: an object with processes,
// memory_mib and cpu_percent, and io_mib_per_second and iops or not, each
// key at most once, a whole number in its bounds. A disk limit given as 0 is
// refused rather than read as left out.
func decodeLimits(raw json.RawMessage) (AccountLimits, error) {
	var given map[string]*int
	keys := map[string]bool{"processes": true, "memory_mib": true, "cpu_percent": true, "io_mib_per_second": true, "iops": true}
	if strictObject(json.NewDecoder(bytes.NewReader(raw)), keys, false, nil, false) != nil || json.Unmarshal(raw, &given) != nil {
		return AccountLimits{}, ErrInvalid
	}
	for _, key := range []string{"processes", "memory_mib", "cpu_percent"} {
		if given[key] == nil {
			return AccountLimits{}, ErrInvalid
		}
	}
	for _, value := range given {
		if value == nil || *value == 0 {
			return AccountLimits{}, ErrInvalid
		}
	}
	var l AccountLimits
	if json.Unmarshal(raw, &l) != nil || !validGivenLimits(l) {
		return AccountLimits{}, ErrInvalid
	}
	return l, nil
}

// limitsOf is the limits an account has: its recorded ones, or the defaults
// for an account recorded before limits were, and for the disk limits of
// one recorded before those were.
func limitsOf(a Account) AccountLimits {
	if a.Limits.given() {
		return a.Limits.withIO(DefaultLimits)
	}
	return DefaultLimits
}

// recordLimits is what the record's account should run with now: a plan
// change in flight counts as done, as a web change in flight does in
// webSites.
func recordLimits(r record) AccountLimits {
	if r.Pending != nil && r.Pending.Action == "plan" && r.LimitsNext.given() {
		return r.LimitsNext.withIO(limitsOf(r.Account))
	}
	return limitsOf(r.Account)
}

// validLimitUID admits only a UID the broker allocates to accounts: never
// root, a system user or anything outside the account range.
func validLimitUID(uid int) bool { return uid >= firstAccountID && uid <= lastAccountID }

// sliceDropInDir is the drop-in directory of the account's user slice,
// relative to /etc/systemd/system, built only from a UID in the account
// range.
func sliceDropInDir(uid int) (string, error) {
	if !validLimitUID(uid) {
		return "", ErrInvalid
	}
	return "user-" + strconv.Itoa(uid) + ".slice.d", nil
}

// ioPathPattern is what a homes path may look like to go into the drop-in's
// IO lines, where systemd reads quotes, spaces and "%" as syntax.
var ioPathPattern = regexp.MustCompile(`^/[A-Za-z0-9/._-]+$`)

// ioPaths are the paths whose disks the drop-in's IO lines limit: the root
// filesystem, where /tmp and /var/tmp usually are, and the homes. systemd
// takes any file's path and finds the disk under its filesystem itself, each
// time it applies the slice (systemd.resource-control(5), v252): the whole
// disk under a partition or an LVM volume on one disk, the volume when it
// spans several. When both paths lead to one disk, it gets the same limits
// twice. A homes path that could be read as anything but a path is left out.
func ioPaths(homes string) []string {
	paths := []string{"/"}
	if ioPathPattern.MatchString(homes) {
		paths = append(paths, homes)
	}
	return paths
}

// renderSliceLimits is the drop-in's whole content, for accounts whose homes
// are in homes. The IO lines are IOReadBandwidthMax and its three siblings,
// the kernel's io.max, which needs no IO scheduler; IOWeight works only with
// bfq or a tuned io.cost, which many servers' disks do not have. Where
// systemd cannot find a path's disk (a network or memory filesystem), it
// logs a warning and skips that path's lines: the other limits hold, and
// nothing fails.
func renderSliceLimits(l AccountLimits, homes string) ([]byte, error) {
	if !validLimits(l) {
		return nil, ErrInvalid
	}
	out := fmt.Appendf(nil, "# Written by the Sifruno broker for one hosting account. Do not edit:\n# the broker rewrites it when the account's plan changes and at its start.\n[Slice]\nTasksMax=%d\nMemoryMax=%dM\nCPUQuota=%d%%\n", l.Processes, l.MemoryMiB, l.CPUPercent)
	// Bytes, because systemd's own M suffix is 1000 x 1000 here.
	bytesPerSecond := int64(l.IOMiBPerSecond) << 20
	for _, path := range ioPaths(homes) {
		out = fmt.Appendf(out, "IOReadBandwidthMax=%s %d\nIOWriteBandwidthMax=%s %d\nIOReadIOPSMax=%s %d\nIOWriteIOPSMax=%s %d\n", path, bytesPerSecond, path, bytesPerSecond, path, l.IOPS, path, l.IOPS)
	}
	return out, nil
}

// errLimitsRejected is the store's answer when an account's slice drop-in
// could not be written or systemd not reloaded: the old drop-in went back
// and the plan change ends rejected with the account unchanged.
var errLimitsRejected = errors.New("account limits not applied")

// applyPlanLimits applies a pending plan change's limits, items[i] being its
// record: the account's slice drop-in first, then, for a live site whose
// limits changed, the site list, so its PHP gets them. A drop-in that cannot
// be written or loaded answers errLimitsRejected, a site list whose config
// fails its test ErrWebRejected; either way the old drop-in is put back.
// Any other site list failure is returned as is and leaves the new drop-in.
// It runs under the web operation's own limit, not the caller's.
func (s *store) applyPlanLimits(ctx context.Context, items []record, i int, old, next AccountLimits) error {
	uid := items[i].Account.UID
	applyCtx, cancel := webContext(ctx)
	defer cancel()
	if s.native.ApplyLimits(applyCtx, uid, next) != nil {
		s.restoreLimits(ctx, uid, old)
		return errLimitsRejected
	}
	if !items[i].Web.enabled() || next == old {
		return nil
	}
	e := s.applySites(ctx, items, items[i].Account.ID)
	if errors.Is(e, ErrWebRejected) {
		s.restoreLimits(ctx, uid, old)
	}
	return e
}

// restoreLimits puts an account's recorded limits back after a rejected
// plan change. Its own failure does not change the answer: the drop-in is
// root's file for this account's slice alone, systemd keeps the limits it
// last loaded, and the broker writes every account's recorded limits again
// at its next start (syncLimitsAtStart) and at the account's next plan
// change, so one account's drop-in never holds up another account. It has
// its own limit: a site list that took most of the previous one must not
// leave it no time.
func (s *store) restoreLimits(ctx context.Context, uid int, old AccountLimits) {
	restoreCtx, cancel := webContext(ctx)
	defer cancel()
	_ = s.native.ApplyLimits(restoreCtx, uid, old)
}

// syncLimitsAtStart writes every account's recorded limits to its slice
// drop-in, removes the drop-ins of UIDs no account holds (a delete whose
// removal failed), and reloads systemd once if anything changed. It runs
// once before the broker's socket accepts requests, so accounts made before
// limits were recorded get DefaultLimits and a drop-in changed outside the
// broker is put right. It changes no record, so nothing is journaled.
func (s *store) syncLimitsAtStart(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	items, err := s.records()
	if err != nil {
		return err
	}
	want := make(map[int]AccountLimits, len(items))
	for _, r := range items {
		want[r.Account.UID] = recordLimits(r)
	}
	return s.native.SyncLimits(ctx, want)
}
