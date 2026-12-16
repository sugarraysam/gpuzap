package nvidia

import (
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/require"

	"github.com/sugarraysam/gpuzap/gpu"
)

func TestKernelHolders(t *testing.T) {
	drm := func(modeset, driver string) fstest.MapFS {
		files := fstest.MapFS{"sys/module/nvidia_drm/parameters/modeset": {Data: []byte(modeset + "\n")}}
		if driver != "" {
			files["sys/module/nvidia/version"] = &fstest.MapFile{Data: []byte(driver + "\n")}
		}
		return files
	}
	tests := []struct {
		name  string
		files fstest.MapFS
		want  []string
	}{
		{name: "nothing", files: fstest.MapFS{}},
		{name: "nvidia-drm with modeset on a 580 driver holds each GPU", files: drm("Y", "580.159.03"), want: []string{"nvidia_drm /dev/nvidia1"}},
		{name: "a reset-aware nvidia-drm", files: drm("Y", "595.44.02")},
		{name: "nvidia-drm without modeset", files: drm("N", "580.159.03")},
		{name: "nvidia-drm on an unknown driver version", files: drm("Y", ""), want: []string{"nvidia_drm /dev/nvidia1"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := kernelHolders{root: tt.files}.Holders(t.Context(), []gpu.DeviceFile{{Path: "/dev/nvidia1", Major: 195, Minor: 1}})
			require.NoError(t, err)
			var lines []string
			for _, h := range got {
				lines = append(lines, h.Module+" "+h.Path)
				require.Contains(t, h.Note, "--unload-modules")
			}
			require.Equal(t, tt.want, lines)
		})
	}
}
