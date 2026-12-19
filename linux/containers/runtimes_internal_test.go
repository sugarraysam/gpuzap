package containers

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/sugarraysam/gpuzap/gpu"
)

type stubRuntime struct {
	pods    map[string]gpu.Pod
	err     error
	stopErr error
	stopped []string
}

func (s *stubRuntime) Pods(context.Context) (map[string]gpu.Pod, error) { return s.pods, s.err }

func (s *stubRuntime) StopContainer(_ context.Context, id string, _ time.Duration) error {
	if s.stopErr != nil {
		return s.stopErr
	}
	s.stopped = append(s.stopped, id)
	return nil
}

func TestRuntimes(t *testing.T) {
	trainer := gpu.Pod{Namespace: "ml", Name: "trainer-0", Container: "trainer"}
	down := errors.New("connection refused")
	tests := []struct {
		name        string
		idle, kube  *stubRuntime
		stop        string
		wantPods    map[string]gpu.Pod
		wantErr     string
		wantStopped [2][]string
		wantStopErr string
	}{
		{
			name:        "the pods of the runtime that runs them, beside an idle one",
			idle:        &stubRuntime{pods: map[string]gpu.Pod{}},
			kube:        &stubRuntime{pods: map[string]gpu.Pod{"c1": trainer}},
			stop:        "c1",
			wantPods:    map[string]gpu.Pod{"c1": trainer},
			wantStopped: [2][]string{nil, {"c1"}},
		},
		{
			name:        "a runtime that does not answer is left out",
			idle:        &stubRuntime{err: down},
			kube:        &stubRuntime{pods: map[string]gpu.Pod{"c1": trainer}},
			stop:        "c1",
			wantPods:    map[string]gpu.Pod{"c1": trainer},
			wantStopped: [2][]string{nil, {"c1"}},
		},
		{
			name:        "no runtime answers",
			idle:        &stubRuntime{err: down},
			kube:        &stubRuntime{err: down},
			stop:        "c1",
			wantErr:     "connection refused",
			wantStopped: [2][]string{{"c1"}, nil},
		},
		{
			name:        "a container no pod lists goes to the first runtime that stops it",
			idle:        &stubRuntime{pods: map[string]gpu.Pod{}, stopErr: errors.New("not found")},
			kube:        &stubRuntime{pods: map[string]gpu.Pod{}},
			stop:        "c2",
			wantPods:    map[string]gpu.Pod{},
			wantStopped: [2][]string{nil, {"c2"}},
		},
		{
			name:        "no runtime stops it",
			idle:        &stubRuntime{pods: map[string]gpu.Pod{}, stopErr: errors.New("not found")},
			kube:        &stubRuntime{pods: map[string]gpu.Pod{}, stopErr: errors.New("not found")},
			stop:        "c2",
			wantPods:    map[string]gpu.Pod{},
			wantStopErr: "stop container c2: not found\nnot found",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rs := runtimes{tt.idle, tt.kube}
			pods, err := rs.Pods(t.Context())
			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
			} else {
				require.NoError(t, err)
				require.Equal(t, tt.wantPods, pods)
			}
			err = rs.StopContainer(t.Context(), tt.stop, time.Second)
			if tt.wantStopErr != "" {
				require.EqualError(t, err, tt.wantStopErr)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tt.wantStopped, [2][]string{tt.idle.stopped, tt.kube.stopped})
		})
	}
}
