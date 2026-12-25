package agent

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/servera-build/servera/internal/protocol"
)

const (
	testMB = uint64(1) << 20
	testGB = uint64(1) << 30
)

// fakeCgroup makes a cgroup as the kernel shows it, with a limit ("max" for none) and what is used under it.
func fakeCgroup(t *testing.T, dir, limit string, used, cache uint64) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	stat := fmt.Sprintf("anon %d\nfile %d\nshmem 7\nactive_file %d\ninactive_file %d\nslab_reclaimable %d\nslab_unreclaimable 9\n",
		used-cache, cache/2, cache/4, cache/4, cache/2)
	for name, text := range map[string]string{"memory.max": limit + "\n", "memory.current": fmt.Sprintln(used), "memory.stat": stat} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func bytesOf(n uint64) string { return fmt.Sprint(n) }

func TestMemoryLimit(t *testing.T) {
	type cgroup struct {
		path, limit string
		used, cache uint64
	}
	for _, tc := range []struct {
		name    string
		cgroups []cgroup
		own     string // the agent's container
		around  string
		bytes   uint64
		used    uint64
	}{
		{"systemd driver, limit on its slice",
			[]cgroup{{"system.slice", bytesOf(4 * testGB), 1600 * testMB, 1000 * testMB}, {"system.slice/docker-a.scope", "max", 50 * testMB, 0}},
			"system.slice/docker-a.scope", "system.slice", 4 * testGB, 600 * testMB},
		{"cgroupfs driver",
			[]cgroup{{"docker", bytesOf(2 * testGB), testGB, 0}, {"docker/a", "max", 50 * testMB, 0}},
			"docker/a", "docker", 2 * testGB, testGB},
		{"a slice in a slice: the lowest on the way up",
			[]cgroup{{"servera.slice", bytesOf(3 * testGB), 2 * testGB, 0}, {"servera.slice/servera-apps.slice", bytesOf(5 * testGB), testGB, 0}, {"servera.slice/servera-apps.slice/docker-a.scope", "max", 50 * testMB, 0}},
			"servera.slice/servera-apps.slice/docker-a.scope", "servera.slice/servera-apps.slice", 3 * testGB, 2 * testGB},
		{"the same limit twice: the upper one has more under it",
			[]cgroup{{"a.slice", bytesOf(3 * testGB), 2 * testGB, 0}, {"a.slice/a-b.slice", bytesOf(3 * testGB), testGB, 0}, {"a.slice/a-b.slice/docker-a.scope", "max", 50 * testMB, 0}},
			"a.slice/a-b.slice/docker-a.scope", "a.slice/a-b.slice", 3 * testGB, 2 * testGB},
		{"a limit on the root, as in a container that runs Docker",
			[]cgroup{{"", bytesOf(2 * testGB), testGB, 0}, {"docker", "max", testGB, 0}, {"docker/a", "max", 50 * testMB, 0}},
			"docker/a", "docker", 2 * testGB, testGB},
		{"no limit",
			[]cgroup{{"system.slice", "max", testGB, 0}, {"system.slice/docker-a.scope", "max", 50 * testMB, 0}},
			"system.slice/docker-a.scope", "system.slice", 8 * testGB, 5 * testGB},
		{"a limit above what the machine has",
			[]cgroup{{"system.slice", bytesOf(16 * testGB), testGB, 0}, {"system.slice/docker-a.scope", "max", 50 * testMB, 0}},
			"system.slice/docker-a.scope", "system.slice", 8 * testGB, 5 * testGB},
		{"limits of the agent's container and of others say nothing",
			[]cgroup{{"system.slice", "max", testGB, 0}, {"system.slice/docker-a.scope", bytesOf(256 * testMB), 50 * testMB, 0}, {"system.slice/docker-b.scope", bytesOf(testGB), 50 * testMB, 0}, {"user.slice", bytesOf(testGB), testMB, 0}},
			"system.slice/docker-a.scope", "system.slice", 8 * testGB, 5 * testGB},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := filepath.Join(t.TempDir(), "cgroup")
			for _, g := range tc.cgroups {
				fakeCgroup(t, filepath.Join(root, g.path), g.limit, g.used, g.cache)
			}
			// The container sees its own cgroup at another path.
			own := filepath.Join(t.TempDir(), "own")
			if err := os.Symlink(filepath.Join(root, tc.own), own); err != nil {
				t.Fatal(err)
			}
			around := cgroupAround(root, own)
			if want := filepath.Join(root, tc.around); around != want {
				t.Fatalf("around the agent: %q, want %q", around, want)
			}
			c := protocol.Capacity{CPUs: 4, MemoryBytes: 8 * testGB, MemoryUsed: 5 * testGB}
			limitMemory(&c, root, around)
			if want := (protocol.Capacity{CPUs: 4, MemoryBytes: tc.bytes, MemoryUsed: tc.used}); c != want {
				t.Errorf("got %d MB of %d MB, want %d MB of %d MB", c.MemoryUsed/testMB, c.MemoryBytes/testMB, want.MemoryUsed/testMB, want.MemoryBytes/testMB)
			}
		})
	}
}

// Without the mount (a stack from before it), without cgroup v2 and with a cgroup that says nothing readable,
// the machine's memory counts.
func TestMemoryLimitUnknown(t *testing.T) {
	root := filepath.Join(t.TempDir(), "cgroup")
	fakeCgroup(t, filepath.Join(root, "docker"), bytesOf(testGB), testMB, 0)
	fakeCgroup(t, filepath.Join(root, "docker/a"), "max", testMB, 0)
	own := filepath.Join(root, "docker/a")
	if err := os.Remove(filepath.Join(root, "docker/memory.stat")); err != nil {
		t.Fatal(err)
	}
	for name, dir := range map[string]string{
		"no mount":               cgroupAround(filepath.Join(root, "missing"), own),
		"no cgroup of its own":   cgroupAround(root, ""),
		"own is not in the tree": cgroupAround(root, t.TempDir()),
		"own is the root":        cgroupAround(root, root),
	} {
		if dir != "" {
			t.Errorf("%s: found %q", name, dir)
		}
	}
	for _, dir := range []string{"", filepath.Join(root, "docker"), filepath.Join(root, "gone")} {
		c := protocol.Capacity{MemoryBytes: 8 * testGB, MemoryUsed: 5 * testGB}
		limitMemory(&c, root, dir)
		if c.MemoryBytes != 8*testGB || c.MemoryUsed != 5*testGB {
			t.Errorf("%q changed the memory: %+v", dir, c)
		}
	}
}
