package containers

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/sugarraysam/gpuzap/gpu"
	"github.com/sugarraysam/gpuzap/internal/schema"
	"github.com/sugarraysam/gpuzap/internal/state"
)

// Evicted records each pod container gpuzap stops in gpuzap's state file,
// so that once no GPU is cordoned it restarts only those.
type Evicted struct {
	// StateFile records the pod containers gpuzap stopped; empty means
	// /run/gpuzap/state.json.
	StateFile string
	// Held lists the device files a container holds. When set, Stop records
	// them and Restart leaves running a container that holds them all again.
	Held func(ctx context.Context, container string) ([]string, error)
}

func (e Evicted) state() state.File { return state.File{Path: e.StateFile} }

// The kubelet names a container's restarts the same, so the pod's UID and the
// container's name find its next container.
func samePod(a, b schema.Pod) bool { return a.UID == b.UID && a.Container == b.Container }

// Stop records the pod of container id and grace, then stops it.
func (e Evicted) Stop(ctx context.Context, r Runtime, id string, grace time.Duration) error {
	pods, err := r.Pods(ctx)
	if err != nil {
		return err
	}
	if p := lookup(pods, id); p != nil {
		rec := schema.EvictedPod{
			Namespace: p.Namespace, Name: p.Name, UID: p.UID, Container: p.Container,
			GracePeriod: grace,
		}
		if e.Held != nil {
			if rec.Held, err = e.Held(ctx, id); err != nil {
				return err
			}
		}
		err := e.state().Update(func(s *schema.State) error {
			s.Pods = append(slices.DeleteFunc(s.Pods, func(q schema.EvictedPod) bool { return samePod(q.Pod, rec.Pod) }), rec)
			return nil
		})
		if err != nil {
			return err
		}
	}
	return r.StopContainer(ctx, id, grace)
}

// Restart stops the running container of each recorded pod so the kubelet
// starts it again. A pod with none starts its next with every GPU once the
// kubelet's back-off ends, so it is returned Waiting and forgotten. A
// container that holds again every file it held when stopped is returned
// Reopened and left running: the kubelet counts a stop as a crash.
func (e Evicted) Restart(ctx context.Context, r Runtime) ([]gpu.Pod, error) {
	s, err := e.state().Read()
	if err != nil || len(s.Pods) == 0 {
		return nil, err
	}
	running, err := r.Pods(ctx)
	if err != nil {
		return nil, err
	}
	var (
		restarted []gpu.Pod
		done      []schema.Pod
		errs      []error
	)
	for _, rec := range s.Pods {
		stopped, found := true, false
		for id, now := range running {
			if now.UID != rec.UID || now.Container != rec.Container {
				continue
			}
			found = true
			if e.reopened(ctx, id, rec.Held) {
				now.Reopened = true
				restarted = append(restarted, now)
				continue
			}
			if err := r.StopContainer(ctx, id, rec.GracePeriod); err != nil {
				errs = append(errs, err)
				stopped = false
				continue
			}
			restarted = append(restarted, now)
		}
		if !found {
			restarted = append(restarted, gpu.Pod{
				Namespace: rec.Namespace, Name: rec.Name, UID: rec.UID, Container: rec.Container,
				GracePeriod: rec.GracePeriod, Waiting: true,
			})
		}
		if stopped {
			done = append(done, rec.Pod)
		}
	}
	errs = append(errs, e.state().Update(func(s *schema.State) error {
		s.Pods = slices.DeleteFunc(s.Pods, func(q schema.EvictedPod) bool {
			return slices.ContainsFunc(done, func(p schema.Pod) bool { return samePod(p, q.Pod) })
		})
		return nil
	}))
	return restarted, errors.Join(errs...)
}

func (e Evicted) reopened(ctx context.Context, id string, held []string) bool {
	if e.Held == nil || len(held) == 0 {
		return false
	}
	now, err := e.Held(ctx, id)
	if err != nil {
		return false
	}
	for _, f := range held {
		if !slices.Contains(now, f) {
			return false
		}
	}
	return true
}
