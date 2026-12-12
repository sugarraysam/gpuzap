package gpu

import (
	"context"
	"time"
)

// Holder is a process with a device file open, the way a Pod runs on a Node.
type Holder struct {
	PID       int
	Command   string
	Unit      string
	Container string
	Path      string
	// Pod is nil outside Kubernetes.
	Pod *Pod
}

// The labels the kubelet puts on every container it creates:
// https://github.com/kubernetes/kubernetes/blob/a47f1247a6227255a141502a548fde1828133c6f/staging/src/k8s.io/kubelet/pkg/types/labels.go#L21-L24
const (
	PodNamespaceLabel  = "io.kubernetes.pod.namespace"
	PodNameLabel       = "io.kubernetes.pod.name"
	PodUIDLabel        = "io.kubernetes.pod.uid"
	ContainerNameLabel = "io.kubernetes.container.name"
)

// Pod is a container of a Kubernetes pod, as the kubelet labelled it.
type Pod struct {
	Namespace string
	Name      string
	UID       string
	// Container is the container's name in the pod spec.
	Container string
	Labels    map[string]string
	// GracePeriod is zero when the kubelet did not record it.
	GracePeriod time.Duration
}

// HolderPolicy is what a vendor's reset requires of the processes holding a GPU.
type HolderPolicy struct {
	// StopUnits are stopped by a drain and started again after it.
	StopUnits []string
	// KeepCommands may hold the GPU through a reset, wherever they run.
	KeepCommands []string
}

type HolderFinder interface {
	Holders(ctx context.Context, files []DeviceFile) ([]Holder, error)
}
