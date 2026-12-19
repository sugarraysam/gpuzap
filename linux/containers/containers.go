package containers

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/sugarraysam/gpuzap/gpu"
	"github.com/sugarraysam/gpuzap/linux/containers/containerd"
	"github.com/sugarraysam/gpuzap/linux/containers/crio"
)

var (
	_ Runtime = containerd.Runtime{}
	_ Runtime = crio.Runtime{}
)

// k3sSocket is the containerd k3s and RKE2 embed: https://github.com/k3s-io/k3s/blob/bd06c36787743a1c805f7b8dcc216d4daac6bb08/pkg/agent/run_linux.go#L15
const k3sSocket = "/run/k3s/containerd/containerd.sock"

// Detect returns the runtime whose socket exists, or nil on a host that runs
// no Kubernetes. On a node with more than one, every call of the Runtime it
// returns fails: gpuzap cannot tell which one runs the kubelet's pods.
func Detect() Runtime { return detect(exists) }

func detect(exists func(string) bool) Runtime {
	var found []string
	for _, s := range []string{containerd.Socket, k3sSocket, crio.Socket} {
		if exists(s) {
			found = append(found, s)
		}
	}
	switch {
	case len(found) == 0:
		return nil
	case len(found) > 1:
		return several(found)
	case found[0] == crio.Socket:
		return crio.New(crio.Socket)
	default:
		return containerd.New(found[0])
	}
}

// several is a node with more than one container runtime.
type several []string

func (s several) err() error {
	return fmt.Errorf("this node runs more than one container runtime (%s): gpuzap needs exactly one", strings.Join(s, ", "))
}

func (s several) Pods(context.Context) (map[string]gpu.Pod, error) { return nil, s.err() }

func (s several) StopContainer(context.Context, string, time.Duration) error { return s.err() }

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// kubeletDir is the kubelet's root directory, there on a Kubernetes node
// whether or not its container runtime runs.
const kubeletDir = "/var/lib/kubelet"

// RuntimeDown is the Note of a container holder on a Kubernetes node whose
// container runtime gpuzap found no socket of.
const RuntimeDown = "no container runtime answers on this Kubernetes node: is containerd or CRI-O running?"

// Resolve sets the Pod of every holder whose container belongs to a pod. It
// asks r only when a holder runs in a container; r may be nil, and on a
// Kubernetes node each container holder then gets RuntimeDown as its Note.
func Resolve(ctx context.Context, r Runtime, holders []gpu.Holder) error {
	return resolve(ctx, r, holders, exists(kubeletDir))
}

func resolve(ctx context.Context, r Runtime, holders []gpu.Holder, kubelet bool) error {
	if !inContainer(holders) {
		return nil
	}
	if r == nil {
		for i := range holders {
			if kubelet && holders[i].Container != "" {
				holders[i].Note = RuntimeDown
			}
		}
		return nil
	}
	pods, err := r.Pods(ctx)
	if err != nil {
		return fmt.Errorf("find the pods of the containers holding the devices: %w", err)
	}
	for i := range holders {
		holders[i].Pod = lookup(pods, holders[i].Container)
	}
	return nil
}

func inContainer(holders []gpu.Holder) bool {
	for _, h := range holders {
		if h.Container != "" {
			return true
		}
	}
	return false
}

// lookup also accepts a prefix of the ID: some cgroup layouts shorten it.
func lookup(pods map[string]gpu.Pod, id string) *gpu.Pod {
	if id == "" {
		return nil
	}
	if p, ok := pods[id]; ok {
		return &p
	}
	for full, p := range pods {
		if strings.HasPrefix(full, id) {
			return &p
		}
	}
	return nil
}
