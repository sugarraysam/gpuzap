// Package holders stands in for linux/holders: it lists the emulated
// processes instead of scanning /proc.
package holders

import (
	"context"
	"slices"

	"github.com/sugarraysam/gpuzap/gpu"
	"github.com/sugarraysam/gpuzap/internal/fakenvidia/internal/machine"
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
		return nil
	})
	return holders, err
}
