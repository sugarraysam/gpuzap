package containers_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/sugarraysam/gpuzap/gpu"
	"github.com/sugarraysam/gpuzap/linux/containers"
)

const trainerID = "4f1c2a0000000000000000000000000000000000000000000000000000000001"

type fakeRuntime struct {
	pods  map[string]gpu.Pod
	err   error
	calls int
}

func (f *fakeRuntime) Pods(context.Context) (map[string]gpu.Pod, error) {
	f.calls++
	return f.pods, f.err
}

func (f *fakeRuntime) StopContainer(context.Context, string, time.Duration) error { return nil }

func TestResolve(t *testing.T) {
	trainer := gpu.Pod{Namespace: "ml", Name: "trainer-0", Container: "trainer"}
	tests := []struct {
		name      string
		runtime   *fakeRuntime
		holders   []gpu.Holder
		want      []*gpu.Pod
		wantCalls int
		wantErr   string
	}{
		{
			name:      "by full container ID",
			runtime:   &fakeRuntime{pods: map[string]gpu.Pod{trainerID: trainer}},
			holders:   []gpu.Holder{{Container: trainerID}},
			want:      []*gpu.Pod{&trainer},
			wantCalls: 1,
		},
		{
			name:      "by the prefix a cgroup path gives",
			runtime:   &fakeRuntime{pods: map[string]gpu.Pod{trainerID: trainer}},
			holders:   []gpu.Holder{{Container: trainerID[:12]}},
			want:      []*gpu.Pod{&trainer},
			wantCalls: 1,
		},
		{
			name:      "a unit and a container outside Kubernetes have no pod",
			runtime:   &fakeRuntime{pods: map[string]gpu.Pod{trainerID: trainer}},
			holders:   []gpu.Holder{{Unit: "nvidia-dcgm.service"}, {Container: "0123456789abcdef"}},
			want:      []*gpu.Pod{nil, nil},
			wantCalls: 1,
		},
		{
			name:    "no container among the holders: the runtime is not asked",
			runtime: &fakeRuntime{err: errors.New("down")},
			holders: []gpu.Holder{{Unit: "nvidia-dcgm.service"}},
			want:    []*gpu.Pod{nil},
		},
		{
			name:      "a runtime that fails",
			runtime:   &fakeRuntime{err: errors.New("down")},
			holders:   []gpu.Holder{{Container: trainerID}},
			wantCalls: 1,
			wantErr:   "find the pods of the containers holding the devices: down",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := containers.Resolve(t.Context(), tt.runtime, tt.holders)
			require.Equal(t, tt.wantCalls, tt.runtime.calls)
			if tt.wantErr != "" {
				require.EqualError(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			got := make([]*gpu.Pod, len(tt.holders))
			for i, h := range tt.holders {
				got[i] = h.Pod
			}
			require.Equal(t, tt.want, got)
		})
	}
}

func TestResolveWithoutARuntime(t *testing.T) {
	holders := []gpu.Holder{{Container: trainerID}}
	require.NoError(t, containers.Resolve(t.Context(), nil, holders))
	require.Nil(t, holders[0].Pod)
}
