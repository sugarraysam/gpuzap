package cri

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	runtimeapi "k8s.io/cri-api/pkg/apis/runtime/v1"
	apitest "k8s.io/cri-api/pkg/apis/testing"
	"k8s.io/cri-client/pkg/fake"

	"github.com/sugarraysam/gpuzap/gpu"
)

const (
	trainerID = "4f1c2a0000000000000000000000000000000000000000000000000000000001"
	exitedID  = "9b7e110000000000000000000000000000000000000000000000000000000002"
	plainID   = "77aa000000000000000000000000000000000000000000000000000000000003"
)

func serve(t *testing.T) (*fake.RemoteRuntime, Client) {
	t.Helper()
	endpoint, err := fake.GenerateEndpoint()
	require.NoError(t, err)
	f := fake.NewFakeRemoteRuntime()
	require.NoError(t, f.Start(endpoint))
	t.Cleanup(f.Stop)
	f.RuntimeService.SetFakeSandboxes([]*apitest.FakePodSandbox{{
		Id: "sandbox-trainer",
		Labels: map[string]string{
			"app": "trainer", gpu.PodNameLabel: "trainer-0", gpu.PodNamespaceLabel: "ml", gpu.PodUIDLabel: "uid-trainer",
		},
	}})
	f.RuntimeService.SetFakeContainers([]*apitest.FakeContainer{
		{
			SandboxID: "sandbox-trainer",
			Id:        trainerID,
			State:     runtimeapi.ContainerState_CONTAINER_RUNNING,
			Labels: map[string]string{
				gpu.PodNameLabel: "trainer-0", gpu.PodNamespaceLabel: "ml", gpu.PodUIDLabel: "uid-trainer", gpu.ContainerNameLabel: "trainer",
			},
			Annotations: map[string]string{gracePeriodAnnotation: "45"},
		},
		{
			SandboxID: "sandbox-trainer",
			Id:        exitedID, State: runtimeapi.ContainerState_CONTAINER_EXITED, Labels: map[string]string{gpu.PodNameLabel: "trainer-0"},
		},
		{Id: plainID, State: runtimeapi.ContainerState_CONTAINER_RUNNING},
	})
	return f, Client{Endpoint: endpoint}
}

func TestPods(t *testing.T) {
	tests := []struct {
		name    string
		inject  map[string]error
		want    map[string]gpu.Pod
		wantErr string
	}{
		{
			name: "running containers that the kubelet labelled",
			want: map[string]gpu.Pod{trainerID: {
				Namespace: "ml", Name: "trainer-0", UID: "uid-trainer", Container: "trainer",
				Labels: map[string]string{"app": "trainer"}, GracePeriod: 45 * time.Second,
			}},
		},
		{
			name:   "a runtime that does not serve CRI has no pods",
			inject: map[string]error{"Version": status.Error(codes.Unimplemented, "no CRI")},
		},
		{
			name:    "a failing runtime",
			inject:  map[string]error{"ListContainers": status.Error(codes.Internal, "boom")},
			wantErr: "list containers",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, c := serve(t)
			for call, err := range tt.inject {
				f.RuntimeService.InjectError(call, err)
			}
			got, err := c.Pods(t.Context())
			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tt.want, got)
		})
	}
}

func TestStopContainer(t *testing.T) {
	f, c := serve(t)
	require.NoError(t, c.StopContainer(t.Context(), trainerID, time.Second))
	require.Equal(t, runtimeapi.ContainerState_CONTAINER_EXITED, f.RuntimeService.Containers[trainerID].State)
	require.ErrorContains(t, c.StopContainer(t.Context(), "nope", time.Second), "stop container nope")
}

func TestSeconds(t *testing.T) {
	tests := []struct {
		in   time.Duration
		want int64
	}{
		{30 * time.Second, 30},
		{1500 * time.Millisecond, 2},
		{0, 0},
		{-time.Second, 0},
	}
	for _, tt := range tests {
		require.Equal(t, tt.want, seconds(tt.in), tt.in)
	}
}
