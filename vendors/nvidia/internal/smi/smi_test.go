package smi_test

import (
	"os"
	"path/filepath"
	"testing"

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
	return smi.Tool{Path: path}, log
}

func TestTool(t *testing.T) {
	const uuid, bdf = "GPU-00000000-0000-0000-0000-000000000003", "0000:18:00.0"
	known := gpu.DeviceInfo{UUID: uuid, PCIAddress: bdf}
	tests := []struct {
		name     string
		info     *gpu.DeviceInfo
		out      string
		code     int
		health   bool
		wantArgs string
		wantErr  string
	}{
		{name: "reset", wantArgs: "--gpu-reset -i " + uuid + "\n"},
		{name: "reset by PCI address while the UUID is unknown", info: &gpu.DeviceInfo{PCIAddress: bdf}, wantArgs: "--gpu-reset -i " + bdf + "\n"},
		{name: "healthy while the UUID was unknown", info: &gpu.DeviceInfo{PCIAddress: bdf}, health: true, out: uuid + "\n", wantArgs: "--query-gpu=uuid --format=csv,noheader -i " + bdf + "\n"},
		{name: "no UUID in the answer", info: &gpu.DeviceInfo{PCIAddress: bdf}, health: true, out: "\n", wantErr: "want a GPU UUID"},
		{name: "reset refused", out: "GPU is currently in use", code: 3, wantErr: "exit status 3: GPU is currently in use"},
		{name: "healthy", health: true, out: uuid + "\n", wantArgs: "--query-gpu=uuid --format=csv,noheader -i " + uuid + "\n"},
		{name: "fell off the bus", health: true, out: "Unable to determine the device handle", code: 4, wantErr: "exit status 4"},
		{name: "another GPU answered", health: true, out: "GPU-other\n", wantErr: `answered "GPU-other"`},
	}
	for _, tt := range tests {
		// Serial: a parallel fork inherits another subtest's write fd to its script, so exec gets ETXTBSY (golang/go#22315).
		t.Run(tt.name, func(t *testing.T) {
			tool, log := fakeSMI(t, tt.out, tt.code)
			info := known
			if tt.info != nil {
				info = *tt.info
			}
			var err error
			if tt.health {
				err = tool.Health(t.Context(), info)
			} else {
				err = tool.Reset(t.Context(), info)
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
