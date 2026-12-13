package smi_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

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
	const uuid = "GPU-00000000-0000-0000-0000-000000000003"
	tests := []struct {
		name     string
		out      string
		code     int
		health   bool
		wantArgs string
		wantErr  string
	}{
		{name: "reset", wantArgs: "--gpu-reset -i " + uuid + "\n"},
		{name: "reset refused", out: "GPU is currently in use", code: 3, wantErr: "exit status 3: GPU is currently in use"},
		{name: "healthy", health: true, out: uuid + "\n", wantArgs: "--query-gpu=uuid --format=csv,noheader -i " + uuid + "\n"},
		{name: "fell off the bus", health: true, out: "Unable to determine the device handle", code: 4, wantErr: "exit status 4"},
		{name: "another GPU answered", health: true, out: "GPU-other\n", wantErr: `answered "GPU-other"`},
	}
	for _, tt := range tests {
		// Not parallel: a fork in one subtest inherits another's write fd to
		// its script, and exec then fails with ETXTBSY (golang/go#22315).
		t.Run(tt.name, func(t *testing.T) {
			tool, log := fakeSMI(t, tt.out, tt.code)
			var err error
			if tt.health {
				err = tool.Health(t.Context(), uuid, uuid)
			} else {
				err = tool.Reset(t.Context(), uuid)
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
