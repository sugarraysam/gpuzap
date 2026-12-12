package gpu_test

import (
	"errors"
	"slices"
	"testing"

	v1 "github.com/sugarraysam/gpuzap/api/v1"
	"github.com/sugarraysam/gpuzap/gpu"
)

func TestSelect(t *testing.T) {
	all := []v1.GPU{
		{Index: 0, BDF: "0000:18:00.0", UUID: "GPU-aaaa"},
		{Index: 1, BDF: "0000:2a:00.0", UUID: "GPU-bbbb"},
		{Index: 2, BDF: "0000:3a:00.0", UUID: "GPU-cccc"},
	}
	tests := []struct {
		name    string
		args    []string
		want    []string
		wantErr error
	}{
		{name: "index", args: []string{"1"}, want: []string{"gpu/1"}},
		{name: "name", args: []string{"gpu/2"}, want: []string{"gpu/2"}},
		{name: "bdf case-insensitive", args: []string{"0000:2A:00.0"}, want: []string{"gpu/1"}},
		{name: "uuid", args: []string{"GPU-cccc"}, want: []string{"gpu/2"}},
		{name: "all", args: []string{"all"}, want: []string{"gpu/0", "gpu/1", "gpu/2"}},
		{name: "sorted and deduplicated", args: []string{"2", "gpu/0", "GPU-cccc"}, want: []string{"gpu/0", "gpu/2"}},
		{name: "unknown index", args: []string{"7"}, wantErr: gpu.ErrNotFound},
		{name: "unknown name", args: []string{"nvidia0"}, wantErr: gpu.ErrNotFound},
		{name: "nothing", args: nil, wantErr: gpu.ErrNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := gpu.Select(all, tt.args)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("Select(%v) error = %v, want %v", tt.args, err, tt.wantErr)
			}
			if names := gpu.Names(got); !slices.Equal(names, tt.want) {
				t.Errorf("Select(%v) = %v, want %v", tt.args, names, tt.want)
			}
		})
	}
}
