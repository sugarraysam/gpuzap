package gate_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/sugarraysam/gpuzap/gpu"
	"github.com/sugarraysam/gpuzap/internal/gate"
)

func TestParse(t *testing.T) {
	tests := []struct {
		in      string
		want    string
		wantErr bool
	}{
		{in: "6.12.94-123.192.amzn2023.x86_64", want: "6.12.94"},
		{in: "580.159.03", want: "580.159.03"},
		{in: "6.8.0-60-generic\n", want: "6.8.0"},
		{in: "7.0", want: "7.0"},
		{in: "6.18.", want: "6.18"},
		{in: "595", want: "595"},
		{in: "", wantErr: true},
		{in: "v6.12", wantErr: true},
		{in: "6..12", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			got, err := gate.Parse(tt.in)
			if tt.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tt.want, got.String())
		})
	}
}

func TestCompare(t *testing.T) {
	tests := []struct {
		a, b string
		want int
	}{
		{a: "580.159.03", b: "595.44.02", want: -1},
		{a: "595.44.02", b: "595.44.02", want: 0},
		{a: "595.44.2", b: "595.44.02", want: 0},
		{a: "595.44.03", b: "595.44.02", want: 1},
		{a: "590.48.01", b: "595.44.02", want: -1},
		{a: "610.43.02", b: "595.44.02", want: 1},
		{a: "6.12", b: "6.12.0", want: 0},
		{a: "6.6.1", b: "6.12", want: -1},
		{a: "7.0", b: "6.18.5", want: 1},
	}
	for _, tt := range tests {
		t.Run(tt.a+" vs "+tt.b, func(t *testing.T) {
			require.Equal(t, tt.want, gate.MustParse(tt.a).Compare(gate.MustParse(tt.b)))
		})
	}
}

func TestGate(t *testing.T) {
	g := gate.Gate{Name: "nvidia-drm's hold is reset-aware", Since: gate.MustParse("595.44.02"), Source: "https://example.org"}
	tests := []struct {
		name        string
		host        gate.Version
		wantApplies bool
		wantExplain string
	}{
		{
			name:        "an older driver",
			host:        gate.MustParse("580.159.03"),
			wantExplain: "nvidia-drm's hold is reset-aware since 595.44.02; this host runs 580.159.03",
		},
		{
			name:        "the first driver",
			host:        gate.MustParse("595.44.02"),
			wantApplies: true,
			wantExplain: "nvidia-drm's hold is reset-aware since 595.44.02; this host runs 595.44.02",
		},
		{
			name:        "an unknown version gets the old behaviour",
			wantExplain: "nvidia-drm's hold is reset-aware since 595.44.02; this host runs an unknown version",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.wantApplies, g.Applies(tt.host))
			require.Equal(t, tt.wantExplain, g.Explain(tt.host))
			require.Equal(t, gpu.Gate{Name: g.Name, Since: "595.44.02", Source: g.Source, Applies: tt.wantApplies}, g.Status(tt.host))
		})
	}
}
