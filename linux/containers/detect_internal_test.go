package containers

import (
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/sugarraysam/gpuzap/gpu"
	"github.com/sugarraysam/gpuzap/linux/containers/containerd"
	"github.com/sugarraysam/gpuzap/linux/containers/crio"
)

func TestDetect(t *testing.T) {
	tests := []struct {
		name    string
		sockets []string
		want    Runtime
	}{
		{name: "containerd", sockets: []string{containerd.Socket}, want: containerd.New(containerd.Socket)},
		{name: "k3s and RKE2 embedded containerd", sockets: []string{k3sSocket}, want: containerd.New(k3sSocket)},
		{name: "CRI-O", sockets: []string{crio.Socket}, want: crio.New(crio.Socket)},
		{name: "containerd beside the embedded one", sockets: []string{k3sSocket, containerd.Socket}, want: several{containerd.Socket, k3sSocket}},
		{name: "embedded containerd beside CRI-O", sockets: []string{crio.Socket, k3sSocket}, want: several{k3sSocket, crio.Socket}},
		{name: "no runtime"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := detect(func(path string) bool { return slices.Contains(tt.sockets, path) })
			require.Equal(t, tt.want, got)
		})
	}
}

func TestSeveralRuntimesRefuse(t *testing.T) {
	r := detect(func(string) bool { return true })
	const want = "this node runs more than one container runtime (/run/containerd/containerd.sock, /run/k3s/containerd/containerd.sock, /run/crio/crio.sock): gpuzap needs exactly one"
	_, err := r.Pods(t.Context())
	require.EqualError(t, err, want)
	require.EqualError(t, r.StopContainer(t.Context(), "0123456789abcdef", time.Second), want)

	holders := []gpu.Holder{{Container: "0123456789abcdef"}}
	require.ErrorContains(t, resolve(t.Context(), r, holders, true), "find the pods of the containers holding the devices: "+want)
}

func TestResolveWithoutARuntime(t *testing.T) {
	tests := []struct {
		name     string
		kubelet  bool
		wantNote string
	}{
		{name: "on a Kubernetes node, the runtime is down", kubelet: true, wantNote: RuntimeDown},
		{name: "off Kubernetes, a container is just a container"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			holders := []gpu.Holder{{Unit: "nvidia-dcgm.service"}, {Container: "0123456789abcdef"}}
			require.NoError(t, resolve(t.Context(), nil, holders, tt.kubelet))
			require.Empty(t, holders[0].Note)
			require.Equal(t, tt.wantNote, holders[1].Note)
			require.Nil(t, holders[1].Pod)
		})
	}
}
