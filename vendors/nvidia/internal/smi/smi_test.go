package smi_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/require"

	"github.com/sugarraysam/gpuzap/gpu"
	"github.com/sugarraysam/gpuzap/vendors/nvidia/internal/smi"
)

// fakeSMI writes an nvidia-smi that logs its arguments, prints out and exits with code.
func fakeSMI(t *testing.T, out string, code int) (smi.Tool, string) {
	t.Helper()
	dir := t.TempDir()
	log := filepath.Join(dir, "args")
	script := "#!/bin/sh\necho \"$@\" > " + log + "\nprintf '%s' '" + out + "'\nexit " + string(rune('0'+code)) + "\n"
	path := filepath.Join(dir, "nvidia-smi")
	require.NoError(t, os.WriteFile(path, []byte(script), 0o700))
	return smi.Tool{Path: path, Proc: fstest.MapFS{"1000/comm": {Data: []byte("nvidia-persiste\n")}}}, log
}

func TestTool(t *testing.T) {
	const uuid, bdf = "GPU-00000000-0000-0000-0000-000000000003", "0000:18:00.0"
	known := gpu.DeviceInfo{UUID: uuid, PCIAddress: bdf}
	tests := []struct {
		name     string
		info     *gpu.DeviceInfo
		out      string
		code     int
		call     string // reset, unless health or persist
		wantArgs string
		wantErr  string
		noDaemon bool
		canceled bool // the caller's ctx is done before the call
	}{
		{name: "reset", wantArgs: "--gpu-reset -i " + uuid + "\n"},
		{name: "reset by PCI address while the UUID is unknown", info: &gpu.DeviceInfo{PCIAddress: bdf}, wantArgs: "--gpu-reset -i " + bdf + "\n"},
		{name: "healthy while the UUID was unknown", info: &gpu.DeviceInfo{PCIAddress: bdf}, call: "health", out: uuid + "\n", wantArgs: "--query-gpu=uuid --format=csv,noheader -i " + bdf + "\n"},
		{name: "no UUID in the answer", info: &gpu.DeviceInfo{PCIAddress: bdf}, call: "health", out: "\n", wantErr: "want a GPU UUID"},
		{name: "reset refused", out: "GPU is currently in use", code: 3, wantErr: "exit status 3: GPU is currently in use"},
		{name: "healthy", call: "health", out: uuid + "\n", wantArgs: "--query-gpu=uuid --format=csv,noheader -i " + uuid + "\n"},
		{name: "fell off the bus", call: "health", out: "Unable to determine the device handle", code: 4, wantErr: "exit status 4"},
		{name: "another GPU answered", call: "health", out: "GPU-other\n", wantErr: `answered "GPU-other"`},
		{name: "persist", call: "persist", out: "Enabled persistence mode for GPU 00000000:18:00.0.\n", wantArgs: "--persistence-mode=1 -i " + uuid + "\n"},
		{name: "persist without nvidia-persistenced", call: "persist", noDaemon: true, wantErr: "nvidia-persistenced is not running"},
		{name: "a reset runs to the end whatever ctx", canceled: true, wantArgs: "--gpu-reset -i " + uuid + "\n"},
		{name: "a health check stops with ctx", call: "health", canceled: true, wantErr: "context canceled"},
		{name: "persist refused", call: "persist", out: "Insufficient Permissions", code: 4, wantErr: "exit status 4: Insufficient Permissions"},
	}
	for _, tt := range tests {
		// Serial: a parallel fork inherits another subtest's write fd to its script, so exec gets ETXTBSY (golang/go#22315).
		t.Run(tt.name, func(t *testing.T) {
			tool, log := fakeSMI(t, tt.out, tt.code)
			if tt.noDaemon {
				tool.Proc = fstest.MapFS{"1000/comm": {Data: []byte("bash\n")}}
			}
			info := known
			if tt.info != nil {
				info = *tt.info
			}
			call := map[string]func(context.Context, gpu.DeviceInfo) error{"health": tool.Health, "persist": tool.Persist}[tt.call]
			if call == nil {
				call = tool.Reset
			}
			ctx, cancel := context.WithCancel(t.Context())
			if tt.canceled {
				cancel()
			}
			defer cancel()
			err := call(ctx, info)
			if tt.noDaemon {
				require.ErrorIs(t, err, errors.ErrUnsupported)
				require.NoFileExists(t, log)
			}
			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			args, err := os.ReadFile(log)
			require.NoError(t, err)
			require.Equal(t, tt.wantArgs, string(args))
		})
	}
}
