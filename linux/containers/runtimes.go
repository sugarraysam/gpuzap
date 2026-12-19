package containers

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"time"

	"github.com/sugarraysam/gpuzap/gpu"
)

// runtimes is every container runtime of a node that runs more than one.
type runtimes []Runtime

// Pods merges the pods of every runtime that answers, and fails only when none does.
func (rs runtimes) Pods(ctx context.Context) (map[string]gpu.Pod, error) {
	all := map[string]gpu.Pod{}
	var errs []error
	for _, r := range rs {
		pods, err := r.Pods(ctx)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		maps.Copy(all, pods)
	}
	if len(errs) == len(rs) {
		return nil, errors.Join(errs...)
	}
	return all, nil
}

// StopContainer stops the container through the runtime whose pods list it,
// else through the first runtime that stops it.
func (rs runtimes) StopContainer(ctx context.Context, id string, grace time.Duration) error {
	for _, r := range rs {
		if pods, err := r.Pods(ctx); err == nil && lookup(pods, id) != nil {
			return r.StopContainer(ctx, id, grace)
		}
	}
	var errs []error
	for _, r := range rs {
		err := r.StopContainer(ctx, id, grace)
		if err == nil {
			return nil
		}
		errs = append(errs, err)
	}
	return fmt.Errorf("stop container %s: %w", id, errors.Join(errs...))
}
