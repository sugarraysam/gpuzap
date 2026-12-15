//go:build e2e

package driver

import (
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/sugarraysam/gpuzap/e2e/internal/lib/gpuzap"
	"github.com/sugarraysam/gpuzap/e2e/internal/lib/profile"
)

func TestNoGPU(t *testing.T) {
	require.Equal(t, "none", profile.Get().Vendor)
	tests := []struct {
		args    string
		wantErr string
	}{
		{args: "get gpus", wantErr: "no NVIDIA or AMD GPU driver loaded; pass --vendor"},
		{args: "get holders", wantErr: "no NVIDIA or AMD GPU driver loaded"},
		{args: "--vendor nvidia get gpus", wantErr: "no NVIDIA driver loaded"},
		{args: "cordon gpu0", wantErr: "no NVIDIA or AMD GPU driver loaded"},
		{args: "drain gpu0", wantErr: "no NVIDIA or AMD GPU driver loaded"},
		{args: "reset gpu0", wantErr: "no NVIDIA or AMD GPU driver loaded"},
		{args: "uncordon all", wantErr: "no NVIDIA or AMD GPU driver loaded"},
	}
	for _, tt := range tests {
		t.Run(tt.args, func(t *testing.T) {
			out, err := gpuzap.Run(t, strings.Fields(tt.args)...)
			require.Error(t, err)
			require.Contains(t, out, tt.wantErr)
		})
	}
	for _, path := range []string{"/sys/fs/bpf/gpuzap", "/run/gpuzap/stopped"} {
		_, err := os.Stat(path)
		require.ErrorIs(t, err, os.ErrNotExist, "gpuzap left %s behind", path)
	}
}
