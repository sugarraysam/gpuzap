package discover_test

import (
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/require"

	"github.com/sugarraysam/gpuzap/vendors/nvidia/internal/discover"
)

// information is the layout nv_procfs_read_gpu_info prints; the values are made
// up. An empty uuid leaves the line out, as the driver does.
func information(model, uuid, bdf, minor string, excluded ...string) *fstest.MapFile {
	uuidLine := ""
	if uuid != "" {
		uuidLine = "GPU UUID: \t " + uuid + "\n"
	}
	excl := "No"
	if len(excluded) > 0 {
		excl = excluded[0]
	}
	return &fstest.MapFile{Data: []byte("Model: \t\t " + model + "\n" +
		"IRQ:   \t\t 0\n" +
		uuidLine +
		"Video BIOS: \t 00.00.00.00.00\n" +
		"Bus Type: \t PCIe\n" +
		"DMA Size: \t 52 bits\n" +
		"DMA Mask: \t 0xfffffffffffff\n" +
		"Bus Location: \t " + bdf + "\n" +
		"Device Minor: \t " + minor + "\n" +
		"GPU Firmware: \t N/A\n" +
		"GPU Excluded:\t " + excl + "\n")}
}

func TestList(t *testing.T) {
	tests := []struct {
		name    string
		fsys    fstest.MapFS
		want    []discover.GPU
		wantErr string
	}{
		{
			name: "two GPUs, sorted by minor",
			fsys: fstest.MapFS{
				"proc/driver/nvidia/gpus/0000:9a:00.0/information": information("NVIDIA H100 80GB HBM3", "GPU-00000000-0000-0000-0000-000000000001", "0000:9a:00.0", "1"),
				"sys/bus/pci/devices/0000:9a:00.0/device":          {Data: []byte("0x2330\n")},
				"proc/driver/nvidia/gpus/0000:18:00.0/information": information("NVIDIA H200", "GPU-00000000-0000-0000-0000-000000000000", "0000:18:00.0", "0"),
				"sys/bus/pci/devices/0000:18:00.0/device":          {Data: []byte("0x2335\n")},
			},
			want: []discover.GPU{
				{Model: "NVIDIA H200", UUID: "GPU-00000000-0000-0000-0000-000000000000", PCIAddress: "0000:18:00.0", PCIDevice: 0x2335, Minor: 0},
				{Model: "NVIDIA H100 80GB HBM3", UUID: "GPU-00000000-0000-0000-0000-000000000001", PCIAddress: "0000:9a:00.0", PCIDevice: 0x2330, Minor: 1},
			},
		},
		{
			name: "an excluded GPU is left out",
			fsys: fstest.MapFS{
				"proc/driver/nvidia/gpus/0000:18:00.0/information": information("NVIDIA H200", "GPU-00000000-0000-0000-0000-000000000000", "0000:18:00.0", "0", "Yes"),
				"proc/driver/nvidia/gpus/0000:2a:00.0/information": information("NVIDIA H200", "GPU-00000000-0000-0000-0000-000000000001", "0000:2a:00.0", "1"),
				"sys/bus/pci/devices/0000:2a:00.0/device":          {Data: []byte("0x2335\n")},
			},
			want: []discover.GPU{
				{Model: "NVIDIA H200", UUID: "GPU-00000000-0000-0000-0000-000000000001", PCIAddress: "0000:2a:00.0", PCIDevice: 0x2335, Minor: 1},
			},
		},
		{
			name: "a UUID the driver does not know yet is empty",
			fsys: fstest.MapFS{
				"proc/driver/nvidia/gpus/0000:18:00.0/information": information("NVIDIA H200", "GPU-????????-????-????-????-????????????", "0000:18:00.0", "0"),
				"sys/bus/pci/devices/0000:18:00.0/device":          {Data: []byte("0x2335\n")},
				"proc/driver/nvidia/gpus/0000:2a:00.0/information": information("NVIDIA H200", "", "0000:2a:00.0", "1"),
				"sys/bus/pci/devices/0000:2a:00.0/device":          {Data: []byte("0x2335\n")},
			},
			want: []discover.GPU{
				{Model: "NVIDIA H200", PCIAddress: "0000:18:00.0", PCIDevice: 0x2335, Minor: 0},
				{Model: "NVIDIA H200", PCIAddress: "0000:2a:00.0", PCIDevice: 0x2335, Minor: 1},
			},
		},
		{
			name:    "no driver",
			fsys:    fstest.MapFS{"proc/version": {}},
			wantErr: "no NVIDIA driver loaded",
		},
		{
			name: "no device minor",
			fsys: fstest.MapFS{
				"proc/driver/nvidia/gpus/0000:18:00.0/information": {Data: []byte("Model: \t\t NVIDIA H200\n")},
			},
			wantErr: "gpu 0000:18:00.0: device minor",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := discover.List(tt.fsys)
			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tt.want, got)
		})
	}
}
