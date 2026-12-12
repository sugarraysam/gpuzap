package gpu

import "context"

// Holder is a process with a device file open, the way a Pod runs on a Node.
type Holder struct {
	PID       int
	Command   string
	Unit      string
	Container string
	Path      string
}

type HolderFinder interface {
	Holders(ctx context.Context, files []DeviceFile) ([]Holder, error)
}
