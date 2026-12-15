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
			p.Printf("evicting %s (dry run)\n", name)
			continue
		}
		p.Printf("evicting %s; the kubelet restarts it in place\n", name)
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

func (Pods) Undrain(context.Context) error { return nil }

func (Pods) DuringReset(context.Context, []Holder) (func(context.Context) error, error) {
	return noUndo, nil
}
