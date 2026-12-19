package containers

import (
	"context"
	"fmt"
	"os"
	"strings"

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

// Detect returns the runtimes whose sockets exist, or nil on a host that runs
// no Kubernetes. A node may run two, such as RKE2's embedded containerd beside
// the distribution's at containerd's own address, so gpuzap asks each.
func Detect() Runtime { return detect(exists) }

func detect(exists func(string) bool) Runtime {
	var found runtimes
	for _, s := range []struct {
		socket string
		new    func(string) Runtime
	}{
		{containerd.Socket, func(s string) Runtime { return containerd.New(s) }},
		{k3sSocket, func(s string) Runtime { return containerd.New(s) }},
		{crio.Socket, func(s string) Runtime { return crio.New(s) }},
	} {
		if exists(s.socket) {
			found = append(found, s.new(s.socket))
		}
	}
	switch len(found) {
	case 0:
		return nil
	case 1:
		return found[0]
	default:
		return found
	}
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// kubeletDir is the kubelet's root directory, there on a Kubernetes node
// whether or not its container runtime runs.
const kubeletDir = "/var/lib/kubelet"

// RuntimeDown is the Note of a container holder on a Kubernetes node that no
// container runtime gpuzap found runs.
const RuntimeDown = "no container runtime answers on this Kubernetes node: is containerd or CRI-O running?"

// Resolve sets the Pod of every holder whose container belongs to a pod. It
// asks r only when a holder runs in a container; r may be nil. On a
// Kubernetes node, a container holder no runtime runs gets RuntimeDown as its Note.
func Resolve(ctx context.Context, r Runtime, holders []gpu.Holder) error {
	return resolve(ctx, r, holders, exists(kubeletDir))
}

func resolve(ctx context.Context, r Runtime, holders []gpu.Holder, kubelet bool) error {
	if !inContainer(holders) {
		return nil
	}
	var pods map[string]gpu.Pod
	if r != nil {
		var err error
		if pods, err = r.Pods(ctx); err != nil {
			return fmt.Errorf("find the pods of the containers holding the devices: %w", err)
		}
	}
	for i := range holders {
		holders[i].Pod = lookup(pods, holders[i].Container)
		if kubelet && holders[i].Container != "" && holders[i].Pod == nil {
			holders[i].Note = RuntimeDown
		}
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
