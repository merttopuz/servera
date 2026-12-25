package agent

import (
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"github.com/servera-build/servera/internal/protocol"
)

// hostCgroups is where the stack shows the agent the host's cgroups, read-only. The agent's own
// /sys/fs/cgroup begins at its container and says nothing of a limit further up. An agent whose stack is
// older than this mount finds nothing here, and counts the machine's memory as before.
const hostCgroups = "/host/cgroup"

// containersCgroup is the host's cgroup that the agent's container is in, beside those it starts:
// system.slice with Docker's systemd driver, docker with cgroupfs, or what the daemon's cgroup-parent says.
// It stays the same for as long as the agent runs.
var containersCgroup = sync.OnceValue(func() string { return cgroupAround(hostCgroups, ownCgroup()) })

// ownCgroup is the cgroup of this container as the container sees it: /sys/fs/cgroup itself, unless it
// shares the host's cgroup namespace.
func ownCgroup() string {
	raw, _ := os.ReadFile("/proc/self/cgroup")
	for line := range strings.Lines(string(raw)) {
		if path, ok := strings.CutPrefix(line, "0::"); ok { // cgroup v2
			return filepath.Join("/sys/fs/cgroup", strings.TrimSpace(path))
		}
	}
	return ""
}

// cgroupAround returns the cgroup under root that holds own, or "". Own is found by being the same
// directory, so it does not matter what Docker calls it.
func cgroupAround(root, own string) string {
	me, err := os.Stat(own)
	if err != nil {
		return ""
	}
	var around string
	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || !d.IsDir() || path == root {
			return nil // also a cgroup that went away meanwhile
		}
		if fi, err := d.Info(); err != nil || !os.SameFile(fi, me) {
			return nil
		}
		around = filepath.Dir(path)
		return fs.SkipAll
	})
	return around
}

// limitMemory makes a server's memory what its containers may take together, when a limit on dir or on a
// cgroup above it, up to root, is lower than what the machine has. The lowest one counts, with what is used
// under it.
func limitMemory(c *protocol.Capacity, root, dir string) {
	var limit uint64
	var at string
	for d := dir; strings.HasPrefix(d, root); d = filepath.Dir(d) {
		raw, _ := os.ReadFile(filepath.Join(d, "memory.max"))
		// "max" is no limit. Of two that are the same, the upper one has more under it.
		if v, err := strconv.ParseUint(strings.TrimSpace(string(raw)), 10, 64); err == nil && (at == "" || v <= limit) {
			limit, at = v, d
		}
	}
	if at == "" || limit >= c.MemoryBytes {
		return
	}
	if used, ok := cgroupMemory(at); ok {
		c.MemoryBytes, c.MemoryUsed = limit, used
	}
}

// cgroupMemory is the memory in use under a cgroup without what the kernel takes back when it is needed: the
// file cache and its own caches, which MemAvailable leaves out for the whole machine too.
func cgroupMemory(dir string) (uint64, bool) {
	raw, err := os.ReadFile(filepath.Join(dir, "memory.current"))
	if err != nil {
		return 0, false
	}
	used, err := strconv.ParseUint(strings.TrimSpace(string(raw)), 10, 64)
	if err != nil {
		return 0, false
	}
	stat, err := os.ReadFile(filepath.Join(dir, "memory.stat"))
	if err != nil {
		return 0, false
	}
	var cache uint64
	for line := range strings.Lines(string(stat)) {
		name, value, _ := strings.Cut(strings.TrimSpace(line), " ")
		switch name {
		case "active_file", "inactive_file", "slab_reclaimable":
			v, _ := strconv.ParseUint(value, 10, 64)
			cache += v
		}
	}
	return used - min(used, cache), true
}
