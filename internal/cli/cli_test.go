package cli_test

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/sugarraysam/gpuzap/internal/cli"
)

func TestScenario(t *testing.T) {
	state := filepath.Join(t.TempDir(), "emulator.json")
	steps := []struct {
		args    string
		want    []string
		wantErr string
	}{
		{args: "get gpus", wantErr: "emulator not initialized"},
		{args: "emulator init --gpus 4", want: []string{"emulating 4 x h100"}},
		{args: "get gpus", want: []string{"gpu3   Ready    H100 SXM5 80GB   0000:04:00.0   0000:04:00.0"}},
		{args: "emulator hold gpu2 --container 4f1c2a9e8d7b6c5a", want: []string{"pid 1002 holds gpu2"}},
		{args: "get holders gpu2", want: []string{
			"gpu2   1000   nvidia-persistenced   nvidia-persistenced.service   -              keep",
			"gpu2   1002   python                -                             4f1c2a9e8d7b   block",
		}},
		{args: "drain gpu2", wantErr: "cannot drain: gpu2 held by pid 1002 (python) in container 4f1c2a9e8d7b"},
		{args: "get gpus", want: []string{"gpu2   Ready,Cordoned"}},
		{args: "emulator hold gpu2", wantErr: "busy"},
		{args: "emulator release 1002", want: []string{"pid 1002 released"}},
		{args: "drain gpu2", want: []string{"gpu2 already cordoned", "evicting unit nvidia-dcgm.service", "gpu2 drained"}},
		{args: "uncordon gpu2", want: []string{"gpu2 uncordoned"}},
		{args: "reset 0000:02:00.0", want: []string{"gpu1 cordoned", "gpu1 drained", "gpu1 uncordoned", "gpu1 reset"}},
		{args: "emulator fault gpu0 --broken", want: []string{"gpu0 faulted"}},
		{args: "reset gpu0", wantErr: "gpu0 unhealthy after reset: emulated fault (left cordoned)"},
		{args: "get gpus", want: []string{"gpu0   NotReady(emulated fault),Cordoned"}},
		{args: "reset gpu9", wantErr: `no GPU "gpu9"`},
		{args: "--vendor nvidia get gpus", wantErr: "nvidia: not implemented yet; use --vendor=fakenvidia"},
	}
	for _, step := range steps {
		var out bytes.Buffer
		cmd := cli.New("test")
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		cmd.SetArgs(append([]string{"--vendor", "fakenvidia", "--emulator-state", state}, strings.Fields(step.args)...))
		err := cmd.ExecuteContext(t.Context())
		if step.wantErr != "" {
			require.ErrorContains(t, err, step.wantErr, step.args)
		} else {
			require.NoError(t, err, step.args)
		}
		for _, want := range step.want {
			require.Contains(t, out.String(), want, step.args)
		}
	}
}
