// Package containerd is the containers.Runtime of containerd, through its CRI plugin.
package containerd

import "github.com/sugarraysam/gpuzap/linux/containers/internal/cri"

const Socket = "/run/containerd/containerd.sock"

type Runtime struct{ cri.Client }

func New(socket string) Runtime { return Runtime{cri.Client{Endpoint: "unix://" + socket}} }
