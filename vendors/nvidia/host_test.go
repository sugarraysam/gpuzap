package nvidia

import (
	"cmp"
	"errors"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/require"

	"github.com/sugarraysam/gpuzap/gpu"
)

func gpuFiles(bdf, minor, pciDevice, model string) fstest.MapFS {
	return fstest.MapFS{
		"proc/driver/nvidia/gpus/" + bdf + "/information": {Data: []byte(
			"Model: \t\t " + model + "\nGPU UUID: \t GPU-" + minor + "\nBus Location: \t " + bdf + "\nDevice Minor: \t " + minor + "\n")},
		"sys/bus/pci/devices/" + bdf + "/device": {Data: []byte(pciDevice + "\n")},
	}
}

func TestDevices(t *testing.T) {
	tests := []struct {
		name          string
		pciDevice     string
		model         string
		wantModel     string
		wantGroup     string
		wantUnsupport bool
	}{
		{name: "H100 SXM5 resets alone", pciDevice: "0x2330", wantGroup: "0000:18:00.0"},
		{name: "H200 SXM resets alone", pciDevice: "0x2335", wantGroup: "0000:18:00.0"},
		{name: "B300 SXM6 resets alone", pciDevice: "0x3182", wantGroup: "0000:18:00.0"},
		{name: "B300 SXM6 the driver names Unknown", pciDevice: "0x3182", model: "Unknown", wantModel: "NVIDIA B300 SXM6", wantGroup: "0000:18:00.0"},
		{name: "B200 resets alone", pciDevice: "0x2901", wantGroup: "0000:18:00.0"},
		{name: "B200 the driver names Unknown", pciDevice: "0x2901", model: "Unknown", wantModel: "NVIDIA B200", wantGroup: "0000:18:00.0"},
		{name: "an unknown model has no reset group", pciDevice: "0x2941", wantUnsupport: true},
		{name: "an unknown model the driver names Unknown", pciDevice: "0x2941", model: "Unknown", wantModel: "Unknown", wantUnsupport: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := devices{root: gpuFiles("0000:18:00.0", "4", tt.pciDevice, cmp.Or(tt.model, "NVIDIA Test"))}.Devices(t.Context())
			require.NoError(t, err)
			require.Len(t, got, 1)
			require.Equal(t, gpu.DeviceInfo{
				Name:       "gpu4",
				Model:      cmp.Or(tt.wantModel, "NVIDIA Test"),
				UUID:       "GPU-4",
				PCIAddress: "0000:18:00.0",
				ResetGroup: tt.wantGroup,
				File:       gpu.DeviceFile{Path: "/dev/nvidia4", Major: 195, Minor: 4},
			}, got[0].Info())
			if tt.wantUnsupport {
				require.ErrorIs(t, got[0].Reset(t.Context()), errors.ErrUnsupported)
			}
		})
	}
}
