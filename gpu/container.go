package gpu

import (
	"context"
	"time"
)

// ContainerManager stops the Kubernetes containers a drain evicts, never their
// pods, so the kubelet restarts them in place.
type ContainerManager interface {
	// StopContainer sends the container's stop signal, then SIGKILL after grace.
	StopContainer(ctx context.Context, id string, grace time.Duration) error
}
