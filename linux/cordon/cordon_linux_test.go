package cordon_test

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"

	"github.com/sugarraysam/gpuzap/gpu"
	"github.com/sugarraysam/gpuzap/linux/cordon"
)

// openEnv makes the test binary open a path, print the error and exit, so a
// test can open a device from another cgroup without any other binary.
const openEnv = "GPUZAP_TEST_OPEN"

func TestMain(m *testing.M) {
	if path := os.Getenv(openEnv); path != "" {
		_, err := unix.Open(path, unix.O_RDONLY|unix.O_CLOEXEC, 0)
		fmt.Println(err)
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// fakeDevice makes a character device no driver answers, so an uncordoned
// open fails with ENXIO and a cordoned one with unix.EBUSY.
func fakeDevice(t *testing.T, minor uint32) gpu.DeviceFile {
	t.Helper()
	if os.Geteuid() != 0 {
		t.Skip("needs root: run make test-root")
	}
	dir := mount(t, "tmpfs")
	f := gpu.DeviceFile{Path: filepath.Join(dir, "fakegpu"), Major: unusedMajor(t), Minor: minor}
	require.NoError(t, unix.Mknod(f.Path, unix.S_IFCHR|0o600, int(unix.Mkdev(f.Major, f.Minor))))
	return f
}

// unusedMajor picks a major reserved for local use that no driver registered.
// 240-254 is avoided: the kernel hands out dynamic majors from 234 to 254.
func unusedMajor(t *testing.T) uint32 {
	t.Helper()
	devices, err := os.ReadFile("/proc/devices")
	require.NoError(t, err)
	chars, _, _ := strings.Cut(string(devices), "Block devices:")
	used := map[uint32]bool{}
	for line := range strings.SplitSeq(chars, "\n") {
		var major uint32
		if _, err := fmt.Sscan(line, &major); err == nil {
			used[major] = true
		}
	}
	for _, major := range []uint32{60, 61, 62, 63, 120, 121, 122, 123, 124, 125, 126, 127} {
		if !used[major] {
			return major
		}
	}
	t.Fatal("every local-use major is registered")
	return 0
}

// mount gives the test its own filesystem, so it runs the same on a host, in
// a container and in a test VM.
func mount(t *testing.T, fstype string) string {
	t.Helper()
	dir := t.TempDir()
	require.NoError(t, unix.Mount(fstype, dir, fstype, 0, ""))
	t.Cleanup(func() { _ = unix.Unmount(dir, unix.MNT_DETACH) })
	return dir
}

func cgroupRoot(t *testing.T) string {
	t.Helper()
	var st unix.Statfs_t
	if unix.Statfs(cordon.DefaultCgroup, &st) == nil && st.Type == unix.CGROUP2_SUPER_MAGIC {
		return cordon.DefaultCgroup
	}
	return mount(t, "cgroup2")
}

func open(path string) error {
	f, err := os.Open(path)
	if err == nil {
		f.Close()
	}
	return err
}

func TestCordonDeniesOpen(t *testing.T) {
	f := fakeDevice(t, 7)
	ctx := t.Context()
	c := cordon.Cordoner{PinDir: mount(t, "bpf"), Cgroup: cgroupRoot(t)}
	t.Cleanup(func() { _ = c.Uncordon(ctx, f) })
	cordoned := func() bool {
		ok, err := c.Cordoned(ctx, f)
		require.NoError(t, err)
		return ok
	}

	require.ErrorIs(t, open(f.Path), unix.ENXIO)
	require.False(t, cordoned())

	require.NoError(t, c.Cordon(ctx, f))
	require.NoError(t, c.Cordon(ctx, f))
	require.ErrorIs(t, open(f.Path), unix.EBUSY)
	require.True(t, cordoned())

	alias := filepath.Join(filepath.Dir(f.Path), "alias")
	require.NoError(t, unix.Mknod(alias, unix.S_IFCHR|0o600, int(unix.Mkdev(f.Major, f.Minor))), "mknod stays allowed")
	require.ErrorIs(t, open(alias), unix.EBUSY)

	require.NoError(t, c.Uncordon(ctx, f))
	require.ErrorIs(t, open(f.Path), unix.ENXIO)
	require.False(t, cordoned())
	require.NoFileExists(t, filepath.Join(c.PinDir, "cordoned"))
	require.NoFileExists(t, filepath.Join(c.PinDir, "exempt"))
	require.NoFileExists(t, filepath.Join(c.PinDir, "link"))
}

// The program follows the cgroup it is attached to, not the device: a process
// in that cgroup is denied, one outside it is not.
func TestCordonCoversOnlyItsCgroup(t *testing.T) {
	f := fakeDevice(t, 8)
	ctx := t.Context()
	child := filepath.Join(cgroupRoot(t), "gpuzap-test-"+strconv.Itoa(os.Getpid()))
	require.NoError(t, os.Mkdir(child, 0o755))
	t.Cleanup(func() { _ = unix.Rmdir(child) })
	c := cordon.Cordoner{PinDir: mount(t, "bpf"), Cgroup: child}
	t.Cleanup(func() { _ = c.Uncordon(ctx, f) })
	require.NoError(t, c.Cordon(ctx, f))

	require.ErrorIs(t, open(f.Path), unix.ENXIO, "this process is outside the cgroup")

	dir, err := os.Open(child)
	require.NoError(t, err)
	defer dir.Close()
	cmd := exec.CommandContext(ctx, os.Args[0])
	cmd.Env = append(os.Environ(), openEnv+"="+f.Path)
	cmd.SysProcAttr = &syscall.SysProcAttr{UseCgroupFD: true, CgroupFD: int(dir.Fd())}
	out, err := cmd.CombinedOutput()
	require.NoError(t, err)
	require.Equal(t, unix.EBUSY.Error(), strings.TrimSpace(string(out)), "the child runs inside the cgroup")
}

// openInChild opens path from a new process started by this one.
func openInChild(t *testing.T, path string) string {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), os.Args[0])
	cmd.Env = append(os.Environ(), openEnv+"="+path)
	out, err := cmd.CombinedOutput()
	require.NoError(t, err)
	return strings.TrimSpace(string(out))
}

func TestExemptLetsThisProcessAndItsChildrenThrough(t *testing.T) {
	f := fakeDevice(t, 9)
	ctx := t.Context()
	c := cordon.Cordoner{PinDir: mount(t, "bpf"), Cgroup: cgroupRoot(t)}
	t.Cleanup(func() { _ = c.Uncordon(ctx, f) })
	require.NoError(t, c.Cordon(ctx, f))
	require.ErrorIs(t, open(f.Path), unix.EBUSY)

	release, err := c.Exempt(ctx)
	require.NoError(t, err)
	exempt := filepath.Join(c.Cgroup, "gpuzap-exempt-"+strconv.Itoa(os.Getpid()))
	require.DirExists(t, exempt)
	require.ErrorIs(t, open(f.Path), unix.ENXIO, "exempt: the open reaches the (absent) driver")
	require.Equal(t, unix.ENXIO.Error(), openInChild(t, f.Path), "a child inherits the exemption")

	require.NoError(t, c.Uncordon(ctx, f))
	require.FileExists(t, filepath.Join(c.PinDir, "link"), "the program stays while an exemption is held")
	require.NoError(t, c.Cordon(ctx, f))

	require.NoError(t, release())
	require.NoDirExists(t, exempt)
	require.ErrorIs(t, open(f.Path), unix.EBUSY, "released: cordoned again")
	require.Equal(t, unix.EBUSY.Error(), openInChild(t, f.Path))

	require.NoError(t, c.Uncordon(ctx, f))
	require.NoFileExists(t, filepath.Join(c.PinDir, "link"))
	require.NoFileExists(t, filepath.Join(c.PinDir, "exempt"))
}

// Two runs share the pinned program: one unloading it after its last uncordon
// must not drop a cordon the other is adding.
func TestConcurrentRunsKeepEachOthersCordons(t *testing.T) {
	x, y := fakeDevice(t, 10), fakeDevice(t, 11)
	ctx := t.Context()
	pins, cgroup := mount(t, "bpf"), cgroupRoot(t)
	a := cordon.Cordoner{PinDir: pins, Cgroup: cgroup}
	b := cordon.Cordoner{PinDir: pins, Cgroup: cgroup}
	t.Cleanup(func() { _ = a.Uncordon(ctx, x); _ = b.Uncordon(ctx, y) })

	for range 100 {
		errs := make(chan error, 2)
		go func() { errs <- errors.Join(a.Cordon(ctx, x), a.Uncordon(ctx, x)) }()
		go func() { errs <- b.Cordon(ctx, y) }()
		require.NoError(t, <-errs)
		require.NoError(t, <-errs)

		require.ErrorIs(t, open(y.Path), unix.EBUSY)
		require.NoError(t, b.Uncordon(ctx, y))
		require.NoFileExists(t, filepath.Join(pins, "link"))
	}
}
