// Package crio is the containers.Runtime of CRI-O.
package crio

import "github.com/sugarraysam/gpuzap/linux/containers/internal/cri"

const Socket = "/run/crio/crio.sock"

type Runtime struct{ cri.Client }

func New(socket string) Runtime { return Runtime{cri.Client{Endpoint: "unix://" + socket}} }
