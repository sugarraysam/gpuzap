package kind

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"

	"github.com/sugarraysam/gpuzap/gpu"
)

// Pods are processes in Kubernetes containers. A drain stops the container,
// never the pod, and the kubelet restarts it in place.
type Pods struct{ *Env }

// Classify keeps a vendor daemon run by a driver container, and leaves any
// other pod to the drain's PodPolicy.
func (p Pods) Classify(holder gpu.Holder) (Action, bool) {
	switch {
	case holder.Pod == nil:
		return "", false
	case VendorDaemon(p.Host.HolderPolicy(), holder):
		return Keep, true
	default:
		return p.Pod(*holder.Pod), true
	}
}

func (p Pods) Drain(ctx context.Context, holders []Holder, dryRun bool) error {
	var (
		wg      sync.WaitGroup
		mu      sync.Mutex
		errs    []error
		stopped []string
	)
	for _, holder := range holders {
		if holder.Action != Evict || slices.Contains(stopped, holder.Container) {
			continue
		}
		stopped = append(stopped, holder.Container)
		name := PodName(*holder.Pod)
		if dryRun {
			p.Log.Info("evicting pod", append(podAttrs(*holder.Pod), "dry_run", true)...)
			continue
		}
		p.Log.Info("evicting pod; the kubelet restarts it in place", podAttrs(*holder.Pod)...)
		grace := p.Grace(*holder.Pod)
		wg.Go(func() {
			if err := p.Host.StopContainer(ctx, holder.Container, grace); err != nil {
				mu.Lock()
				errs = append(errs, fmt.Errorf("stop %s: %w", name, err))
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	return errors.Join(errs...)
}

// Undrain restarts the containers a drain stopped once no GPU stays
// cordoned: the kubelet restarted them under the cordon, without it.
func (p Pods) Undrain(ctx context.Context, last bool) error {
	if !last {
		return nil
	}
	restarted, err := p.Host.RestartPods(ctx)
	for _, pod := range restarted {
		if pod.Reopened {
			p.Log.Info("pod already holds its GPUs again; leaving it running", podAttrs(pod)...)
			continue
		}
		if pod.Waiting {
			p.Log.Info("pod in the kubelet's crash-loop back-off; it starts with every GPU when that ends, "+
				"5 minutes at most by default, or at once if the pod is deleted", podAttrs(pod)...)
			continue
		}
		p.Log.Info("restarting pod so it opens every GPU", podAttrs(pod)...)
	}
	if err != nil {
		return fmt.Errorf("restart the pods a drain evicted: %w", err)
	}
	return nil
}
