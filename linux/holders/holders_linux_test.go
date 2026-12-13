package holders_test

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"

	"github.com/sugarraysam/gpuzap/gpu"
	"github.com/sugarraysam/gpuzap/linux/holders"
)

// alias makes a node for a memory device, such as /dev/zero (1:5), under
// another name, the way a container's /dev holds its own copy of a GPU's node.
func alias(t *testing.T, minor uint32) gpu.DeviceFile {
	t.Helper()
	if os.Geteuid() != 0 {
		t.Skip("needs root: run make test-kernel")
	}
	dir := t.TempDir()
	require.NoError(t, unix.Mount("tmpfs", dir, "tmpfs", 0, ""))
	t.Cleanup(func() { _ = unix.Unmount(dir, unix.MNT_DETACH) })
	f := gpu.DeviceFile{Path: filepath.Join(dir, "gpu-alias"), Major: 1, Minor: minor}
	require.NoError(t, unix.Mknod(f.Path, unix.S_IFCHR|0o600, int(unix.Mkdev(f.Major, f.Minor))))
	return f
}

func holdsIt(t *testing.T, f gpu.DeviceFile) bool {
	t.Helper()
	return holdsItVia(t, holders.Finder{}, f)
}

func holdsItVia(t *testing.T, finder holders.Finder, f gpu.DeviceFile) bool {
	t.Helper()
	found, err := finder.Holders(t.Context(), []gpu.DeviceFile{f})
	require.NoError(t, err)
	i := slices.IndexFunc(found, func(h gpu.Holder) bool { return h.PID == os.Getpid() })
	if i < 0 {
		return false
	}
	require.Equal(t, f.Path, found[i].Path)
	require.NotEmpty(t, found[i].Command)
	return true
}

func TestHoldersMatchDeviceNumberNotPath(t *testing.T) {
	f := alias(t, 5)
	require.False(t, holdsIt(t, f))

	file, err := os.Open(f.Path)
	require.NoError(t, err)
	require.True(t, holdsIt(t, f), "an open fd on a node with another name")
	require.NoError(t, file.Close())
	require.False(t, holdsIt(t, f))
}

// A GPU mapping stays backed by its device file. /dev/mem (1:1) is one too;
// a private /dev/zero mapping is anonymous memory since Linux 7.4 (fe73aa910ea5).
func TestHoldersFindMappingsWithoutFd(t *testing.T) {
	f := alias(t, 1)
	fd, err := unix.Open(f.Path, unix.O_RDONLY|unix.O_CLOEXEC, 0)
	require.NoError(t, err)
	mem, err := unix.Mmap(fd, 0, os.Getpagesize(), unix.PROT_READ, unix.MAP_SHARED)
	require.NoError(t, err)
	require.NoError(t, unix.Close(fd))

	require.True(t, holdsIt(t, f), "the mapping keeps the file open after close")
	require.NoError(t, unix.Munmap(mem))
	require.False(t, holdsIt(t, f))
}

// A Finder from NewFinder keeps its iterators loaded across calls, and each
// call sees only the devices it asked about.
func TestCachedFinderAnswersEachCallAlone(t *testing.T) {
	f := alias(t, 5)
	finder := holders.NewFinder()
	t.Cleanup(func() { require.NoError(t, finder.Close()) })
	file, err := os.Open(f.Path)
	require.NoError(t, err)
	defer file.Close()

	require.True(t, holdsItVia(t, finder, f))
	full := gpu.DeviceFile{Path: "/dev/full", Major: 1, Minor: 7}
	require.False(t, holdsItVia(t, finder, full), "1:5 from the last call is forgotten")
	require.True(t, holdsItVia(t, finder, f))
}
