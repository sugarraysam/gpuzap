// Package holders stands in for linux/holders: it lists the emulated
// processes instead of scanning /proc.
package holders

import (
	"context"
	"slices"

	"github.com/sugarraysam/gpuzap/gpu"
	"github.com/sugarraysam/gpuzap/vendors/fakenvidia/internal/machine"
)

type Finder struct {
	Store machine.Store
}

func (f Finder) Holders(ctx context.Context, files []gpu.DeviceFile) (holders []gpu.Holder, err error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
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
