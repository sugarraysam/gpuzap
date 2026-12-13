package nvidia

import (
	"errors"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/require"

	"github.com/sugarraysam/gpuzap/gpu"
)

func gpuFiles(bdf, minor, pciDevice string) fstest.MapFS {
	return fstest.MapFS{
		"proc/driver/nvidia/gpus/" + bdf + "/information": {Data: []byte(
			"Model: \t\t NVIDIA Test\nGPU UUID: \t GPU-" + minor + "\nBus Location: \t " + bdf + "\nDevice Minor: \t " + minor + "\n")},
		"sys/bus/pci/devices/" + bdf + "/device": {Data: []byte(pciDevice + "\n")},
	}
}

func TestDevices(t *testing.T) {
	tests := []struct {
		name          string
		pciDevice     string
		wantGroup     string
		wantUnsupport bool
	}{
		{name: "H100 SXM5 resets alone", pciDevice: "0x2330", wantGroup: "0000:18:00.0"},
		{name: "H200 SXM resets alone", pciDevice: "0x2335", wantGroup: "0000:18:00.0"},
		{name: "H100 SXM5 64GB resets alone", pciDevice: "0x2337", wantGroup: "0000:18:00.0"},
		{name: "H100 SXM5 94GB resets alone", pciDevice: "0x2339", wantGroup: "0000:18:00.0"},
		{name: "H800 SXM5 resets alone", pciDevice: "0x2324", wantGroup: "0000:18:00.0"},
		{name: "H100 PCIe has no reset group yet", pciDevice: "0x2331", wantUnsupport: true},
		{name: "B200 resets alone", pciDevice: "0x2901", wantGroup: "0000:18:00.0"},
		{name: "HGX B200 168GB resets alone", pciDevice: "0x2909", wantGroup: "0000:18:00.0"},
		{name: "B300 SXM6 resets alone", pciDevice: "0x3182", wantGroup: "0000:18:00.0"},
		{name: "GB200 (NVL72) has no reset group", pciDevice: "0x2941", wantUnsupport: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := devices{root: gpuFiles("0000:18:00.0", "4", tt.pciDevice)}.Devices(t.Context())
			require.NoError(t, err)
			require.Len(t, got, 1)
			require.Equal(t, gpu.DeviceInfo{
				Name:       "gpu4",
				Model:      "NVIDIA Test",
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
