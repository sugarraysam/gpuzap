package linux_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/sugarraysam/gpuzap/gpu"
	"github.com/sugarraysam/gpuzap/linux"
)

type driver struct {
	info gpu.DriverInfo
	err  error
}

func (d driver) Driver(context.Context) (gpu.DriverInfo, error) { return d.info, d.err }

func TestInspect(t *testing.T) {
	gates := []gpu.Gate{{Name: "a behaviour", Since: "2.0", Applies: true}}
	tests := []struct {
		name    string
		driver  gpu.DriverReader
		want    gpu.HostInfo
		wantErr bool
	}{
		{name: "no vendor driver", want: gpu.HostInfo{Kernel: "6.12.94"}, wantErr: true},
		{
			name:   "the driver's version and gates",
			driver: driver{info: gpu.DriverInfo{Name: "nvidia", Version: "2.1", Gates: gates}},
			want:   gpu.HostInfo{Kernel: "6.12.94", Driver: gpu.DriverInfo{Name: "nvidia", Version: "2.1", Gates: gates}},
		},
		{
			name:    "the kernel when no driver is loaded",
			driver:  driver{info: gpu.DriverInfo{Name: "nvidia"}, err: errors.New("no driver loaded")},
			want:    gpu.HostInfo{Kernel: "6.12.94", Driver: gpu.DriverInfo{Name: "nvidia"}},
			wantErr: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := linux.Host{Kernel: "6.12.94", Driver: tt.driver}.Inspect(t.Context())
			require.Equal(t, tt.wantErr, err != nil)
			require.Equal(t, tt.want, got)
		})
	}
}
