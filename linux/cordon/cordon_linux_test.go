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
	"time"

	"github.com/cilium/ebpf"
	"github.com/cilium/ebpf/asm"
	"github.com/cilium/ebpf/link"
	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"

	"github.com/sugarraysam/gpuzap/gpu"
	"github.com/sugarraysam/gpuzap/linux/cordon"
)

// openEnv makes the test binary open a path, print the error and exit, so a
// test can open a device from another cgroup without any other binary.
const openEnv = "GPUZAP_TEST_OPEN"

// sleepEnv makes the test binary wait to be killed, a process that keeps its
// cgroup populated.
const sleepEnv = "GPUZAP_TEST_SLEEP"

func TestMain(m *testing.M) {
	if os.Getenv(sleepEnv) != "" {
		select {}
	}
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

	require.NoError(t, c.Cordon(ctx, f, 0))
	require.NoError(t, c.Cordon(ctx, f, 0))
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
	require.NoError(t, c.Cordon(ctx, f, 0))

	require.ErrorIs(t, open(f.Path), unix.ENXIO, "this process is outside the cgroup")
	require.Equal(t, unix.EBUSY.Error(), openInCgroup(t, child, f.Path), "the child runs inside the cgroup")
}

// runc gives each container cgroup its own device program (BPF_F_ALLOW_MULTI);
// the kernel denies when any program from the cgroup up to the root denies.
func TestCordonHoldsInsideAContainerCgroup(t *testing.T) {
	tests := []struct {
		name     string
		cordon   bool
		hasOwn   bool
		allowOwn bool
		want     unix.Errno
	}{
		{name: "the container's own program allows the device", cordon: true, hasOwn: true, allowOwn: true, want: unix.EBUSY},
		{name: "the container has no program of its own", cordon: true, want: unix.EBUSY},
		{name: "uncordoned: the container's program lets the open through", hasOwn: true, allowOwn: true, want: unix.ENXIO},
		{name: "uncordoned: the container's program denies the device", hasOwn: true, want: unix.EPERM},
	}
	for i, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := fakeDevice(t, 20+uint32(i))
			ctx := t.Context()
			root := cgroupRoot(t)
			container := filepath.Join(root, "gpuzap-test-container-"+strconv.Itoa(os.Getpid()))
			require.NoError(t, os.Mkdir(container, 0o755))
			t.Cleanup(func() { _ = unix.Rmdir(container) })
			if tt.hasOwn {
				runtimeProgram(t, container, tt.allowOwn)
			}
			c := cordon.Cordoner{PinDir: mount(t, "bpf"), Cgroup: root}
			t.Cleanup(func() { _ = c.Uncordon(ctx, f) })
			if tt.cordon {
				require.NoError(t, c.Cordon(ctx, f, 0))
			}

			require.Equal(t, tt.want.Error(), openInCgroup(t, container, f.Path))
		})
	}
}

// runtimeProgram attaches a device program to cgroup the way runc does, one
// that allows every device or none.
func runtimeProgram(t *testing.T, cgroup string, allow bool) {
	t.Helper()
	verdict := int32(0)
	if allow {
		verdict = 1
	}
	prog, err := ebpf.NewProgram(&ebpf.ProgramSpec{
		Type:         ebpf.CGroupDevice,
		License:      "Apache-2.0",
		Instructions: asm.Instructions{asm.Mov.Imm(asm.R0, verdict), asm.Return()},
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = prog.Close() })
	dir, err := os.Open(cgroup)
	require.NoError(t, err)
	t.Cleanup(func() { _ = dir.Close() })
	opts := link.RawAttachProgramOptions{
		Target:  int(dir.Fd()),
		Program: prog,
		Attach:  ebpf.AttachCGroupDevice,
		Flags:   unix.BPF_F_ALLOW_MULTI,
	}
	require.NoError(t, link.RawAttachProgram(opts))
	t.Cleanup(func() {
		_ = link.RawDetachProgram(link.RawDetachProgramOptions{Target: opts.Target, Program: prog, Attach: opts.Attach})
	})
}

// openInCgroup opens path from a new process started inside cgroup.
func openInCgroup(t *testing.T, cgroup, path string) string {
	t.Helper()
	dir, err := os.Open(cgroup)
	require.NoError(t, err)
	defer dir.Close()
	cmd := exec.CommandContext(t.Context(), os.Args[0])
	cmd.Env = append(os.Environ(), openEnv+"="+path)
	cmd.SysProcAttr = &syscall.SysProcAttr{UseCgroupFD: true, CgroupFD: int(dir.Fd())}
	out, err := cmd.CombinedOutput()
	require.NoError(t, err)
	return strings.TrimSpace(string(out))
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
	require.NoError(t, c.Cordon(ctx, f, 0))
	require.ErrorIs(t, open(f.Path), unix.EBUSY)

	release, err := c.Exempt(ctx)
	require.NoError(t, err)
	exempt := filepath.Join(c.Cgroup, "gpuzap-exempt-"+strconv.Itoa(os.Getpid()))
	require.DirExists(t, exempt)
	require.ErrorIs(t, open(f.Path), unix.ENXIO, "exempt: the open reaches the (absent) driver")
	require.Equal(t, unix.ENXIO.Error(), openInChild(t, f.Path), "a child inherits the exemption")

	require.NoError(t, c.Uncordon(ctx, f))
	require.FileExists(t, filepath.Join(c.PinDir, "link"), "the program stays while an exemption is held")
	require.NoError(t, c.Cordon(ctx, f, 0))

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
		go func() { errs <- errors.Join(a.Cordon(ctx, x, 0), a.Uncordon(ctx, x)) }()
		go func() { errs <- b.Cordon(ctx, y, 0) }()
		require.NoError(t, <-errs)
		require.NoError(t, <-errs)

		require.ErrorIs(t, open(y.Path), unix.EBUSY)
		require.NoError(t, b.Uncordon(ctx, y))
		require.NoFileExists(t, filepath.Join(pins, "link"))
	}
}

// crashedRun leaves what a run killed while exempt leaves: an exempt cgroup
// and its id in the exempt map. With keepAlive a child it started still runs.
func crashedRun(t *testing.T, c cordon.Cordoner, pid int, keepAlive bool) (dir string, kill func()) {
	t.Helper()
	dir = filepath.Join(c.Cgroup, "gpuzap-exempt-"+strconv.Itoa(pid))
	require.NoError(t, os.Mkdir(dir, 0o755))
	t.Cleanup(func() { _ = unix.Rmdir(dir) })
	var st unix.Stat_t
	require.NoError(t, unix.Stat(dir, &st))
	m, err := ebpf.LoadPinnedMap(filepath.Join(c.PinDir, "exempt"), nil)
	require.NoError(t, err)
	defer m.Close()
	require.NoError(t, m.Update(st.Ino, uint64(0), ebpf.UpdateAny))
	kill = func() {}
	if !keepAlive {
		return dir, kill
	}
	fd, err := os.Open(dir)
	require.NoError(t, err)
	defer fd.Close()
	cmd := exec.CommandContext(t.Context(), os.Args[0])
	cmd.Env = append(os.Environ(), sleepEnv+"=1")
	cmd.SysProcAttr = &syscall.SysProcAttr{UseCgroupFD: true, CgroupFD: int(fd.Fd())}
	require.NoError(t, cmd.Start())
	kill = func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }
	t.Cleanup(kill)
	return dir, kill
}

func TestUncordonPrunesExemptionsOfCrashedRuns(t *testing.T) {
	tests := []struct {
		name      string
		keepAlive bool
		noCgroup  bool
		wantKept  bool
	}{
		{name: "an empty exempt cgroup is removed"},
		{name: "an exempt id whose cgroup is gone is dropped", noCgroup: true},
		{name: "an exempt cgroup with a live process stays", keepAlive: true, wantKept: true},
	}
	for i, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := fakeDevice(t, uint32(20+i))
			ctx := t.Context()
			c := cordon.Cordoner{PinDir: mount(t, "bpf"), Cgroup: cgroupRoot(t)}
			t.Cleanup(func() { _ = c.Uncordon(ctx, f) })
			require.NoError(t, c.Cordon(ctx, f, 0))
			dir, kill := crashedRun(t, c, 4_000_000+i, tt.keepAlive)
			if tt.noCgroup {
				require.NoError(t, unix.Rmdir(dir))
			}

			require.NoError(t, c.Uncordon(ctx, f))
			if !tt.wantKept {
				require.NoDirExists(t, dir)
				require.NoFileExists(t, filepath.Join(c.PinDir, "link"), "nothing left: the program is unloaded")
				return
			}
			require.DirExists(t, dir)
			require.FileExists(t, filepath.Join(c.PinDir, "link"), "a live exemption keeps the program")

			kill()
			require.NoError(t, c.Uncordon(ctx, f))
			require.NoDirExists(t, dir)
			require.NoFileExists(t, filepath.Join(c.PinDir, "link"))
		})
	}
}

func TestLeaseLapsesUnlessRenewed(t *testing.T) {
	const lease = 400 * time.Millisecond
	tests := []struct {
		name     string
		renew    bool
		newLease time.Duration
		want     error
	}{
		{name: "lapsed: the device reopens", want: unix.ENXIO},
		{name: "made permanent before it lapses", renew: true, newLease: 0, want: unix.EBUSY},
		{name: "renewed before it lapses", renew: true, newLease: lease, want: unix.EBUSY},
	}
	for i, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := fakeDevice(t, uint32(30+i))
			ctx := t.Context()
			c := cordon.Cordoner{PinDir: mount(t, "bpf"), Cgroup: cgroupRoot(t)}
			t.Cleanup(func() { _ = c.Uncordon(ctx, f) })

			require.NoError(t, c.Cordon(ctx, f, lease))
			require.ErrorIs(t, open(f.Path), unix.EBUSY)
			time.Sleep(lease / 2)
			if tt.renew {
				require.NoError(t, c.Cordon(ctx, f, tt.newLease))
			}
			time.Sleep(lease * 3 / 4)

			require.ErrorIs(t, open(f.Path), tt.want)
			cordoned, err := c.Cordoned(ctx, f)
			require.NoError(t, err)
			require.Equal(t, errors.Is(tt.want, unix.EBUSY), cordoned)
		})
	}
}

func TestUnloadDropsLapsedCordons(t *testing.T) {
	x, y := fakeDevice(t, 40), fakeDevice(t, 41)
	ctx := t.Context()
	c := cordon.Cordoner{PinDir: mount(t, "bpf"), Cgroup: cgroupRoot(t)}
	t.Cleanup(func() { _ = c.Uncordon(ctx, x); _ = c.Uncordon(ctx, y) })

	require.NoError(t, c.Cordon(ctx, x, 50*time.Millisecond))
	require.NoError(t, c.Cordon(ctx, y, 0))
	time.Sleep(100 * time.Millisecond)

	require.NoError(t, c.Uncordon(ctx, y))
	require.NoFileExists(t, filepath.Join(c.PinDir, "link"), "a lapsed cordon does not keep the program")
}

// sleeper starts a process in a new cgroup under root and returns the cgroup and
// the process, the way a daemon a reset keeps runs in its own unit.
func sleeper(t *testing.T, root, name string) (string, int) {
	t.Helper()
	dir := filepath.Join(root, name+"-"+strconv.Itoa(os.Getpid()))
	require.NoError(t, os.Mkdir(dir, 0o755))
	fd, err := os.Open(dir)
	require.NoError(t, err)
	defer fd.Close()
	cmd := exec.CommandContext(t.Context(), os.Args[0])
	cmd.Env = append(os.Environ(), sleepEnv+"=1")
	cmd.SysProcAttr = &syscall.SysProcAttr{UseCgroupFD: true, CgroupFD: int(fd.Fd())}
	require.NoError(t, cmd.Start())
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait(); _ = unix.Rmdir(dir) })
	return dir, cmd.Process.Pid
}

func TestExemptHoldersLetsTheirCgroupThrough(t *testing.T) {
	const lease = 300 * time.Millisecond
	f := fakeDevice(t, 50)
	ctx := t.Context()
	c := cordon.Cordoner{PinDir: mount(t, "bpf"), Cgroup: cgroupRoot(t)}
	t.Cleanup(func() { _ = c.Uncordon(ctx, f) })
	unit, pid := sleeper(t, c.Cgroup, "gpuzap-test-daemon")
	other, _ := sleeper(t, c.Cgroup, "gpuzap-test-other")
	require.NoError(t, c.Cordon(ctx, f, 0))
	require.Equal(t, unix.EBUSY.Error(), openInCgroup(t, unit, f.Path))

	release, err := c.ExemptHolders(ctx, []gpu.Holder{{PID: pid}, {PID: pid}, {Module: "nvidia_drm"}, {PID: 1 << 30}}, lease)
	require.NoError(t, err)
	require.Equal(t, unix.ENXIO.Error(), openInCgroup(t, unit, f.Path), "the holder's cgroup is exempt")
	require.Equal(t, unix.EBUSY.Error(), openInCgroup(t, other, f.Path), "another cgroup is not")
	require.ErrorIs(t, open(f.Path), unix.EBUSY, "nor is the caller")

	time.Sleep(2 * lease)
	require.Equal(t, unix.ENXIO.Error(), openInCgroup(t, unit, f.Path), "renewed past its lease")
	require.NoError(t, c.Uncordon(ctx, f))
	require.FileExists(t, filepath.Join(c.PinDir, "link"), "a pruning run keeps a live exemption")
	require.NoError(t, c.Cordon(ctx, f, 0))
	require.Equal(t, unix.ENXIO.Error(), openInCgroup(t, unit, f.Path))

	require.NoError(t, release())
	require.Equal(t, unix.EBUSY.Error(), openInCgroup(t, unit, f.Path), "released: cordoned again")
	require.NoError(t, c.Uncordon(ctx, f))
	require.NoFileExists(t, filepath.Join(c.PinDir, "link"))
}

// A run that dies stops renewing its holders' exemption: it lapses, and the
// next run's prune drops it.
func TestHolderExemptionLapsesWhenItsRunDies(t *testing.T) {
	f := fakeDevice(t, 51)
	ctx := t.Context()
	c := cordon.Cordoner{PinDir: mount(t, "bpf"), Cgroup: cgroupRoot(t)}
	t.Cleanup(func() { _ = c.Uncordon(ctx, f) })
	unit, _ := sleeper(t, c.Cgroup, "gpuzap-test-daemon")
	require.NoError(t, c.Cordon(ctx, f, 0))
	var st unix.Stat_t
	require.NoError(t, unix.Stat(unit, &st))
	var now unix.Timespec
	require.NoError(t, unix.ClockGettime(unix.CLOCK_BOOTTIME, &now))
	m, err := ebpf.LoadPinnedMap(filepath.Join(c.PinDir, "exempt"), nil)
	require.NoError(t, err)
	defer m.Close()
	require.NoError(t, m.Update(st.Ino, uint64(now.Nano())+uint64(200*time.Millisecond), ebpf.UpdateAny))

	require.Equal(t, unix.ENXIO.Error(), openInCgroup(t, unit, f.Path))
	time.Sleep(300 * time.Millisecond)
	require.Equal(t, unix.EBUSY.Error(), openInCgroup(t, unit, f.Path), "lapsed")

	require.NoError(t, c.Uncordon(ctx, f))
	require.NoFileExists(t, filepath.Join(c.PinDir, "link"), "prune dropped the lapsed exemption")
}
