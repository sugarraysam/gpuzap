// Package holders stands in for linux/holders: it lists the emulated
// processes instead of scanning /proc.
package holders

import (
	"context"
	"slices"

	"github.com/sugarraysam/gpuzap/gpu"
	"github.com/sugarraysam/gpuzap/internal/fakehost/internal/machine"
	"github.com/sugarraysam/gpuzap/internal/gate"
	"github.com/sugarraysam/gpuzap/internal/nvidiadrm"
)

type Finder struct {
	Store machine.Store
}

func (f Finder) Holders(_ context.Context, files []gpu.DeviceFile) (holders []gpu.Holder, err error) {
	err = f.Store.View(func(s *machine.State) error {
		for _, p := range s.Processes {
			for _, file := range files {
				if slices.Contains(p.Paths, file.Path) {
					holders = append(holders, gpu.Holder{
						PID: p.PID, Command: p.Command, Unit: p.Unit, Container: p.Container, Pod: p.Pod, Path: file.Path,
					})
				}
			}
		}
		if s.DRMBlocks() {
			v, _ := gate.Parse(s.Driver)
			holders = append(holders, nvidiadrm.Holders(v, files)...)
		}
		return nil
	})
	return holders, err
}
