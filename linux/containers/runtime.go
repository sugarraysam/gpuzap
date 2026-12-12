// Package containers finds the Kubernetes pod of a container holding a GPU,
// and stops containers, through the node's container runtime.
package containers

import (
	"context"

	"github.com/sugarraysam/gpuzap/gpu"
)

// Runtime is the Kubernetes container runtime of a node.
type Runtime interface {
	gpu.ContainerManager
	// Pods maps the ID of each running pod container to its pod.
	Pods(ctx context.Context) (map[string]gpu.Pod, error)
}
