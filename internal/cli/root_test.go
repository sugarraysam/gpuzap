package cli

import (
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/require"
)

func TestDetectVendor(t *testing.T) {
	nvidia := "proc/driver/nvidia/gpus/0000:18:00.0/information"
	amd := "sys/class/kfd/kfd/topology/nodes/1/properties"
	tests := []struct {
		name    string
		files   []string
		want    string
		wantErr string
	}{
		{name: "nvidia", files: []string{nvidia}, want: "nvidia"},
		{name: "amd", files: []string{amd}, want: "amd"},
		{name: "no driver", wantErr: "no NVIDIA or AMD GPU driver loaded"},
		{name: "both", files: []string{nvidia, amd}, wantErr: "drivers of nvidia and amd loaded"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := fstest.MapFS{}
			for _, f := range tt.files {
				root[f] = &fstest.MapFile{}
			}
			got, err := detectVendor(root)
			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tt.want, got)
		})
	}
}
