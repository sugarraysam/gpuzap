package machine_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/sugarraysam/gpuzap/gpu"
	"github.com/sugarraysam/gpuzap/internal/fakehost/internal/machine"
)

func TestRestartEvicted(t *testing.T) {
	pod := gpu.Pod{Namespace: "ml", Name: "trainer-0", UID: "uid-1", Container: "trainer"}
	tests := []struct {
		name         string
		heldAfter    []string
		wantReopened bool
		wantRunning  string
	}{
		{name: "holding every GPU it held again, it is left running", heldAfter: []string{"/dev/nvidia3"}, wantReopened: true, wantRunning: "c2"},
		{name: "missing a GPU it held, it is restarted", heldAfter: []string{"/dev/nvidia4"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := machine.State{Processes: []machine.Process{{PID: 1, Container: "c1", Pod: &pod, Paths: []string{"/dev/nvidia3"}}}}
			s.Evict("c1")
			s.Processes = []machine.Process{{PID: 2, Container: "c2", Pod: &pod, Paths: tt.heldAfter}}

			got := s.RestartEvicted()
			require.Len(t, got, 1)
			require.Equal(t, tt.wantReopened, got[0].Reopened)
			require.Empty(t, s.Evicted)
			if tt.wantRunning != "" {
				require.Equal(t, tt.wantRunning, s.Processes[0].Container)
			} else {
				require.NotEqual(t, "c2", s.Processes[0].Container)
			}
		})
	}
}
