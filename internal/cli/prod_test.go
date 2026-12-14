//go:build !emulator

package cli_test

import (
	"bytes"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/sugarraysam/gpuzap/internal/cli"
)

func TestReleaseBuildHasNoEmulator(t *testing.T) {
	tests := []struct {
		args    string
		wantErr string
	}{
		{args: "emulator init", wantErr: `unknown command "emulator"`},
		{args: "--emulator-state x get gpus", wantErr: "unknown flag: --emulator-state"},
		{args: "--vendor fakenvidia get gpus", wantErr: `unknown vendor "fakenvidia": want auto, nvidia, amd`},
	}
	for _, tt := range tests {
		t.Run(tt.args, func(t *testing.T) {
			var out bytes.Buffer
			cmd := cli.New("test")
			cmd.SetOut(&out)
			cmd.SetErr(&out)
			cmd.SetArgs(strings.Fields(tt.args))
			require.ErrorContains(t, cmd.ExecuteContext(t.Context()), tt.wantErr)
		})
	}
}
