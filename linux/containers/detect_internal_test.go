package containers

import (
	"slices"
	"testing"

	"github.com/stretchr/testify/require"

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
		{name: "containerd before the embedded one", sockets: []string{k3sSocket, containerd.Socket}, want: containerd.New(containerd.Socket)},
		{name: "embedded containerd before CRI-O", sockets: []string{crio.Socket, k3sSocket}, want: containerd.New(k3sSocket)},
		{name: "no runtime"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := detect(func(path string) bool { return slices.Contains(tt.sockets, path) })
			require.Equal(t, tt.want, got)
		})
	}
}
