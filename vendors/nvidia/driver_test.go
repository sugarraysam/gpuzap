package nvidia

import (
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/require"

	"github.com/sugarraysam/gpuzap/gpu"
)

func TestDriver(t *testing.T) {
	const procVersion = "NVRM version: NVIDIA UNIX Open Kernel Module for x86_64  580.159.03  Release Build  (builder@example)  Thu Jan  1 00:00:00 UTC 2026\nGCC version:  gcc version 13.3.0\n"
	tests := []struct {
		name        string
		files       fstest.MapFS
		wantVersion string
		wantApplies bool
		wantErr     string
	}{
		{
			name:        "the module's version",
			files:       fstest.MapFS{"sys/module/nvidia/version": {Data: []byte("580.159.03\n")}},
			wantVersion: "580.159.03",
		},
		{
			name:        "a reset-aware nvidia-drm",
			files:       fstest.MapFS{"sys/module/nvidia/version": {Data: []byte("595.44.02\n")}},
			wantVersion: "595.44.02",
			wantApplies: true,
		},
		{
			name:        "procfs when sysfs has no version",
			files:       fstest.MapFS{"proc/driver/nvidia/version": {Data: []byte(procVersion)}},
			wantVersion: "580.159.03",
		},
		{
			name:    "an unreadable procfs line",
			files:   fstest.MapFS{"proc/driver/nvidia/version": {Data: []byte("NVRM version: unknown\n")}},
			wantErr: "no version number",
		},
		{
			name:    "no driver",
			files:   fstest.MapFS{},
			wantErr: "no NVIDIA driver loaded",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := devices{root: tt.files}.Driver(t.Context())
			require.Equal(t, "nvidia", got.Name)
			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tt.wantVersion, got.Version)
			require.Len(t, got.Gates, 1)
			require.Equal(t, gpu.Gate{
				Name:    "nvidia-drm's hold is reset-aware",
				Since:   "595.44.02",
				Source:  got.Gates[0].Source,
				Applies: tt.wantApplies,
			}, got.Gates[0])
		})
	}
}
