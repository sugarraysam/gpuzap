package containers

import (
	"slices"
	"testing"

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
		{name: "containerd beside the embedded one: both", sockets: []string{k3sSocket, containerd.Socket}, want: runtimes{containerd.New(containerd.Socket), containerd.New(k3sSocket)}},
		{name: "embedded containerd beside CRI-O: both", sockets: []string{crio.Socket, k3sSocket}, want: runtimes{containerd.New(k3sSocket), crio.New(crio.Socket)}},
		{name: "no runtime"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := detect(func(path string) bool { return slices.Contains(tt.sockets, path) })
			require.Equal(t, tt.want, got)
		})
	}
}

func TestResolveNotesAContainerNoRuntimeRuns(t *testing.T) {
	idle := &stubRuntime{pods: map[string]gpu.Pod{}}
	tests := []struct {
		name     string
		runtime  Runtime
		kubelet  bool
		wantNote string
	}{
		{name: "on a Kubernetes node, no runtime", kubelet: true, wantNote: RuntimeDown},
		{name: "on a Kubernetes node, only a runtime that does not run it", runtime: idle, kubelet: true, wantNote: RuntimeDown},
		{name: "off Kubernetes, a container is just a container"},
		{name: "off Kubernetes, with a runtime that does not run it", runtime: idle},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			holders := []gpu.Holder{{Unit: "nvidia-dcgm.service"}, {Container: "0123456789abcdef"}}
			require.NoError(t, resolve(t.Context(), tt.runtime, holders, tt.kubelet))
			require.Empty(t, holders[0].Note)
			require.Equal(t, tt.wantNote, holders[1].Note)
			require.Nil(t, holders[1].Pod)
		})
	}
}
