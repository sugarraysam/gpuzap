// Package cri talks to a container runtime over the Kubernetes CRI, with the
// client the kubelet and crictl use.
package cri

import (
	"context"
	"fmt"
	"math"
	"strconv"
	"time"

	"github.com/go-logr/logr"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	internalapi "k8s.io/cri-api/pkg/apis"
	runtimeapi "k8s.io/cri-api/pkg/apis/runtime/v1"
	remote "k8s.io/cri-client/pkg"
	"k8s.io/klog/v2"

	"github.com/sugarraysam/gpuzap/gpu"
)

// gracePeriodAnnotation is where the kubelet records a pod's terminationGracePeriodSeconds:
// https://github.com/kubernetes/kubernetes/blob/a47f1247a6227255a141502a548fde1828133c6f/pkg/kubelet/kuberuntime/labels.go#L125-L127
const gracePeriodAnnotation = "io.kubernetes.pod.terminationGracePeriod"

type Client struct {
	Endpoint string
}

func (c Client) connect(ctx context.Context) (internalapi.RuntimeService, error) {
	return remote.NewRemoteRuntimeServiceBuilder().
		WithEndpoint(c.Endpoint).
		WithConnectionTimeout(10 * time.Second).
		Build(ctx)
}

// quiet keeps the client's klog output off gpuzap's stderr; errors come back as values.
func quiet(ctx context.Context) context.Context { return klog.NewContext(ctx, logr.Discard()) }

// Pods returns no pods from a runtime that does not serve CRI, such as the
// containerd that Docker bundles.
func (c Client) Pods(ctx context.Context) (map[string]gpu.Pod, error) {
	ctx = quiet(ctx)
	rs, err := c.connect(ctx)
	if status.Code(err) == codes.Unimplemented {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer rs.Close(ctx)
	containers, err := rs.ListContainers(ctx, &runtimeapi.ContainerFilter{
		State: &runtimeapi.ContainerStateValue{State: runtimeapi.ContainerState_CONTAINER_RUNNING},
	})
	if err != nil {
		return nil, fmt.Errorf("list containers: %w", err)
	}
	sandboxes, err := rs.ListPodSandbox(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("list pod sandboxes: %w", err)
	}
	podLabels := map[string]map[string]string{}
	for _, s := range sandboxes {
		podLabels[s.GetId()] = s.GetLabels()
	}
	pods := map[string]gpu.Pod{}
	for _, c := range containers {
		labels := c.GetLabels()
		if labels[gpu.PodNameLabel] == "" {
			continue
		}
		pods[c.GetId()] = gpu.Pod{
			Namespace:   labels[gpu.PodNamespaceLabel],
			Name:        labels[gpu.PodNameLabel],
			UID:         labels[gpu.PodUIDLabel],
			Container:   labels[gpu.ContainerNameLabel],
			Labels:      ownLabels(podLabels[c.GetPodSandboxId()]),
			GracePeriod: gracePeriod(c.GetAnnotations()[gracePeriodAnnotation]),
		}
	}
	return pods, nil
}

// ownLabels drops the three labels the kubelet adds to a sandbox.
func ownLabels(sandbox map[string]string) map[string]string {
	out := map[string]string{}
	for k, v := range sandbox {
		if k != gpu.PodNameLabel && k != gpu.PodNamespaceLabel && k != gpu.PodUIDLabel {
			out[k] = v
		}
	}
	return out
}

func gracePeriod(seconds string) time.Duration {
	n, err := strconv.ParseInt(seconds, 10, 64)
	if err != nil || n < 0 || n > math.MaxInt64/int64(time.Second) {
		return 0
	}
	return time.Duration(n) * time.Second
}

// StopContainer has the runtime send the container's stop signal, then
// SIGKILL once grace has passed.
func (c Client) StopContainer(ctx context.Context, id string, grace time.Duration) error {
	ctx = quiet(ctx)
	rs, err := c.connect(ctx)
	if err != nil {
		return err
	}
	defer rs.Close(ctx)
	if err := rs.StopContainer(ctx, id, seconds(grace)); err != nil {
		return fmt.Errorf("stop container %s: %w", id, err)
	}
	return nil
}

// seconds rounds up: CRI counts whole seconds, and 0 means kill at once.
func seconds(d time.Duration) int64 {
	return int64((max(d, 0) + time.Second - 1) / time.Second)
}
