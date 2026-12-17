package gpu

import (
	"context"
	"time"
)

// Holder holds a device file, the way a Pod runs on a Node: a process with
// the file open, or a kernel module that took a reference on the device.
type Holder struct {
	// Module names a kernel module holding the device; such a holder has no
	// PID, Command, Unit or Container.
	Module string
	// Note says why a module holds the device and what releases it.
	Note      string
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
	// Waiting is set by ContainerManager.RestartPods on a pod it found with
	// no container running: the kubelet starts the next one at the end of
	// its crash-loop back-off.
	Waiting bool
	// Reopened is set by ContainerManager.RestartPods on a pod whose running
	// container holds again every GPU it held when gpuzap stopped it; it is
	// left running.
	Reopened bool
}

// HolderPolicy is what a vendor's reset requires of the processes holding a GPU.
type HolderPolicy struct {
	// StopUnits are stopped by a drain and started again after it.
	StopUnits []string
	// KeepCommands may hold the GPU through a reset, wherever they run.
	KeepCommands []string
	// UnloadModules are kernel modules a drain may unload, when the caller
	// asks for it, and the last undrain loads again.
	UnloadModules []string
}

// HolderFinder finds the holders of the files: processes, and the kernel
// modules the vendor knows of.
type HolderFinder interface {
	Holders(ctx context.Context, files []DeviceFile) ([]Holder, error)
}
