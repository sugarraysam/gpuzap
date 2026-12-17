package gpu

import (
	"context"
	"time"
)

// ContainerManager stops the Kubernetes containers a drain evicts, never their
// pods, so the kubelet restarts them in place.
type ContainerManager interface {
	// StopContainer sends the container's stop signal, then SIGKILL after
	// grace, and records the container's pod for RestartPods.
	StopContainer(ctx context.Context, id string, grace time.Duration) error
	// RestartPods stops the running container of each pod gpuzap stopped a
	// container of, so the kubelet starts it again with every GPU, then
	// forgets them. It returns the pods it restarted, those with no
	// container running marked Waiting, and those whose container already
	// holds again every GPU it held marked Reopened and left running.
	RestartPods(ctx context.Context) ([]Pod, error)
}
