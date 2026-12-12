// Package linux builds a gpu.Host from the Linux building blocks in its
// subpackages: an eBPF cordon, BPF iterators that find holders and systemd
// over D-Bus. A vendor only brings its devices and its unit policy.
package linux

import (
	"github.com/sugarraysam/gpuzap/gpu"
	"github.com/sugarraysam/gpuzap/linux/cordon"
	"github.com/sugarraysam/gpuzap/linux/holders"
	"github.com/sugarraysam/gpuzap/linux/units"
)

var _ gpu.Host = Host{}

type Host struct {
	gpu.DeviceLister
	cordon.Cordoner
	holders.Finder
	units.Manager
	Policy gpu.UnitPolicy
}

func NewHost(devices gpu.DeviceLister, policy gpu.UnitPolicy) Host {
	return Host{DeviceLister: devices, Finder: holders.NewFinder(), Policy: policy}
}

func (h Host) UnitPolicy() gpu.UnitPolicy { return h.Policy }
