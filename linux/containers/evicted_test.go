package containers_test

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/sugarraysam/gpuzap/gpu"
	"github.com/sugarraysam/gpuzap/internal/schema"
	"github.com/sugarraysam/gpuzap/linux/containers"
)

type stoppingRuntime struct {
	pods    map[string]gpu.Pod
	failing string
	stopped map[string]time.Duration
}

func (r *stoppingRuntime) Pods(context.Context) (map[string]gpu.Pod, error) { return r.pods, nil }

func (r *stoppingRuntime) StopContainer(_ context.Context, id string, grace time.Duration) error {
	if id == r.failing {
		return errors.New("runtime refused")
	}
	r.stopped[id] = grace
	return nil
}

func TestEvicted(t *testing.T) {
	trainer := gpu.Pod{Namespace: "ml", Name: "trainer-0", UID: "uid-1", Container: "trainer", Labels: map[string]string{"app": "x"}}
	other := gpu.Pod{Namespace: "ml", Name: "other-0", UID: "uid-2", Container: "main"}
	tests := []struct {
		name         string
		after        map[string]gpu.Pod // the running containers once the kubelet restarted them
		failing      string
		wantStopped  map[string]time.Duration
		wantPods     []string
		wantErr      string
		wantRecorded bool
		// held is what each container holds; nil leaves Evicted.Held unset.
		held map[string][]string
	}{
		{
			name:        "the pod's next container is stopped with the drain's grace period",
			after:       map[string]gpu.Pod{"c2": trainer, "o1": other},
			wantStopped: map[string]time.Duration{"c2": 7 * time.Second},
			wantPods:    []string{"trainer-0"},
		},
		{
			name:        "a pod with no running container, in back-off, is returned waiting and forgotten",
			after:       map[string]gpu.Pod{"o1": other},
			wantStopped: map[string]time.Duration{},
			wantPods:    []string{"trainer-0 waiting"},
		},
		{
			name:        "a container holding again every GPU it held is left running",
			after:       map[string]gpu.Pod{"c2": trainer, "o1": other},
			held:        map[string][]string{"c1": {"/dev/nvidia3"}, "c2": {"/dev/nvidia3", "/dev/nvidia4"}},
			wantStopped: map[string]time.Duration{},
			wantPods:    []string{"trainer-0 reopened"},
		},
		{
			name:        "a container missing a GPU it held is restarted",
			after:       map[string]gpu.Pod{"c2": trainer, "o1": other},
			held:        map[string][]string{"c1": {"/dev/nvidia3", "/dev/nvidia4"}, "c2": {"/dev/nvidia4"}},
			wantStopped: map[string]time.Duration{"c2": 7 * time.Second},
			wantPods:    []string{"trainer-0"},
		},
		{
			name:        "a container that held no GPU when stopped is restarted",
			after:       map[string]gpu.Pod{"c2": trainer, "o1": other},
			held:        map[string][]string{"c2": {"/dev/nvidia3"}},
			wantStopped: map[string]time.Duration{"c2": 7 * time.Second},
			wantPods:    []string{"trainer-0"},
		},
		{
			name:         "a stop the runtime refuses is kept for the next uncordon",
			after:        map[string]gpu.Pod{"c2": trainer},
			failing:      "c2",
			wantStopped:  map[string]time.Duration{},
			wantErr:      "runtime refused",
			wantRecorded: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := containers.Evicted{StateFile: filepath.Join(t.TempDir(), "state.json")}
			if tt.held != nil {
				e.Held = func(_ context.Context, id string) ([]string, error) { return tt.held[id], nil }
			}
			r := &stoppingRuntime{pods: map[string]gpu.Pod{"c1": trainer, "o1": other}, stopped: map[string]time.Duration{}}
			require.NoError(t, e.Stop(t.Context(), r, "c1", 7*time.Second))
			require.Equal(t, map[string]time.Duration{"c1": 7 * time.Second}, r.stopped)

			r.pods, r.failing, r.stopped = tt.after, tt.failing, map[string]time.Duration{}
			restarted, err := e.Restart(t.Context(), r)
			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
			} else {
				require.NoError(t, err)
			}
			require.Equal(t, tt.wantStopped, r.stopped)
			var names []string
			for _, p := range restarted {
				if p.Waiting {
					p.Name += " waiting"
				}
				if p.Reopened {
					p.Name += " reopened"
				}
				names = append(names, p.Name)
			}
			require.Equal(t, tt.wantPods, names)
			data, err := os.ReadFile(e.StateFile)
			if !tt.wantRecorded {
				require.ErrorIs(t, err, fs.ErrNotExist, "an empty state leaves no file")
			} else {
				require.NoError(t, err)
				require.NoError(t, schema.Validate("state.schema.json", data))
				require.Contains(t, string(data), `"uid": "uid-1"`)
			}

			r.stopped = map[string]time.Duration{}
			if !tt.wantRecorded {
				_, err = e.Restart(t.Context(), r)
				require.NoError(t, err)
				require.Empty(t, r.stopped, "forgotten after the restart")
			}
		})
	}
}
