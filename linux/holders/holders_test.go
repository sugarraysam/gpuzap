package holders

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/prometheus/procfs"
	"github.com/stretchr/testify/require"

	"github.com/sugarraysam/gpuzap/gpu"
)

func TestParseCgroup(t *testing.T) {
	id := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	tests := []struct {
		cgroup, unit, container string
	}{
		{"/system.slice/nvidia-dcgm.service", "nvidia-dcgm.service", ""},
		{"/kubepods.slice/kubepods-burstable.slice/kubepods-burstable-pod1.slice/cri-containerd-" + id + ".scope", "", id},
		{"/system.slice/docker-" + id + ".scope", "", id},
		{"/kubepods/burstable/pod1/" + id, "", id},
		{"/kubepods.slice/kubepods-besteffort.slice/kubepods-besteffort-pod1.slice/crio-" + id + ".scope/container", "", id},
		{"/system.slice/trainer.service/payload", "trainer.service", ""},
		{"/system.slice/docker-" + id + ".scope/init.scope/system.slice/app.service", "", id},
		{"/user.slice/user-1000.slice/session-3.scope", "", ""},
		{"/", "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.cgroup, func(t *testing.T) {
			unit, container := parseCgroup(tt.cgroup)
			require.Equal(t, tt.unit, unit)
			require.Equal(t, tt.container, container)
		})
	}
}

func TestDescribeAll(t *testing.T) {
	root := t.TempDir()
	fakeProc(t, root, 100, "nv-hostengine", "/system.slice/nvidia-dcgm.service")
	fakeProc(t, root, 200, "python", "/kubepods/burstable/pod1/"+
		"0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef")
	fs, err := procfs.NewFS(root)
	require.NoError(t, err)
	gpu0 := gpu.DeviceFile{Path: "/dev/nvidia0", Major: 195, Minor: 0}
	gpu1 := gpu.DeviceFile{Path: "/dev/nvidia1", Major: 195, Minor: 1}

	got := describeAll(fs, []found{{200, gpu1}, {100, gpu0}, {100, gpu1}, {100, gpu0}, {300, gpu0}})
	require.Equal(t, []gpu.Holder{
		{PID: 100, Command: "nv-hostengine", Unit: "nvidia-dcgm.service", Path: "/dev/nvidia0"},
		{PID: 100, Command: "nv-hostengine", Unit: "nvidia-dcgm.service", Path: "/dev/nvidia1"},
		{PID: 200, Command: "python", Container: "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef", Path: "/dev/nvidia1"},
		{PID: 300, Path: "/dev/nvidia0"},
	}, got, "one holder per process and device, even when it has the device open twice or has exited")
}

func fakeProc(t *testing.T, root string, pid int, comm, cgroup string) {
	t.Helper()
	dir := filepath.Join(root, strconv.Itoa(pid))
	require.NoError(t, os.MkdirAll(dir, 0o750))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "comm"), []byte(comm+"\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "cgroup"), []byte("0::"+cgroup+"\n"), 0o600))
}
