// Package siteuse records how much CPU and memory each hosting account uses,
// from the cgroup v2 files of its user slice. The panel reads them as its own
// unprivileged user: the kernel makes them world-readable, so the root broker
// has no part in it.
//
// The slice is user-<uid>.slice, the one the account's limits are set on. It
// holds the website's PHP, its cron jobs and its SFTP sessions. It does not
// hold what other services do for the website: the web server sending files,
// the database, email and backups.
package siteuse

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// DefaultRoot is where Linux mounts cgroup v2.
const DefaultRoot = "/sys/fs/cgroup"

// maxCgroupFile is more than any of the files read here holds.
const maxCgroupFile = 64 << 10

// counters is one reading of a slice. CPU, throttled periods, out-of-memory
// events and kills count from when the slice was made.
type counters struct {
	cpuUsec   uint64
	throttled uint64 // periods in which the CPU limit held the slice back
	// oomKills counts the slice's processes the kernel stopped for any
	// reason; limitHits only the times a memory limit of the slice was
	// reached. A kill without one is the server running short.
	oomKills  uint64
	limitHits uint64
	// memory leaves out the file cache and the kernel's reclaimable slab,
	// which the kernel gives back when the slice needs the room; cache is
	// what was left out. The limit counts both.
	memory    uint64
	cache     uint64
	processes uint64
}

// errNotLoaded is a slice that does not exist: nothing of the account runs.
var errNotLoaded = errors.New("slice not loaded")

// available says whether root is a cgroup v2 hierarchy. Without this, a
// server with none would read as every website using nothing.
func available(root string) bool {
	_, err := os.Stat(filepath.Join(root, "cgroup.controllers"))
	return err == nil
}

func sliceDir(root string, uid int) string {
	return filepath.Join(root, "user.slice", "user-"+strconv.Itoa(uid)+".slice")
}

func readFile(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, maxCgroupFile+1))
	if err != nil {
		return "", err
	}
	if len(raw) > maxCgroupFile {
		return "", errors.New(path + " is larger than a cgroup file")
	}
	return string(raw), nil
}

// keyed reads the "name value" lines of cpu.stat, memory.stat and
// memory.events.
func keyed(text string) map[string]uint64 {
	out := map[string]uint64{}
	for _, line := range strings.Split(text, "\n") {
		name, value, ok := strings.Cut(line, " ")
		if !ok {
			continue
		}
		if n, err := strconv.ParseUint(value, 10, 64); err == nil {
			out[name] = n
		}
	}
	return out
}

func single(text string) (uint64, error) {
	return strconv.ParseUint(strings.TrimSpace(text), 10, 64)
}

// readSlice reads one account's slice. errNotLoaded means there is none; any
// other error means the use is not known, which is not the same as zero.
func readSlice(root string, uid int) (counters, error) {
	dir := sliceDir(root, uid)
	var c counters
	var failed error
	read := func(name string) string {
		if failed != nil {
			return ""
		}
		text, err := readFile(filepath.Join(dir, name))
		failed = err
		return text
	}
	cpu := read("cpu.stat")
	current := read("memory.current")
	stat := read("memory.stat")
	events := read("memory.events")
	pids := read("pids.current")
	if failed != nil {
		// A slice removed while it was read answers one of several errors.
		if _, err := os.Stat(dir); errors.Is(err, fs.ErrNotExist) {
			return counters{}, errNotLoaded
		}
		return counters{}, failed
	}
	usage := keyed(cpu)
	used, ok := usage["usage_usec"]
	if !ok {
		return counters{}, errors.New("cpu.stat has no usage_usec")
	}
	// nr_throttled is there only while the cpu controller is on.
	c.cpuUsec, c.throttled = used, usage["nr_throttled"]
	e := keyed(events)
	c.oomKills, c.limitHits = e["oom_kill"], e["oom"]
	total, err := single(current)
	if err != nil {
		return counters{}, errors.New("memory.current is not a number")
	}
	m := keyed(stat)
	// The two file LRU lists hold the cache of files on disk; shared memory
	// and tmpfs are on the other lists, and stay counted.
	cache := m["active_file"] + m["inactive_file"] + m["slab_reclaimable"]
	c.cache = min(cache, total)
	c.memory = total - c.cache
	if c.processes, err = single(pids); err != nil {
		return counters{}, errors.New("pids.current is not a number")
	}
	return c, nil
}
