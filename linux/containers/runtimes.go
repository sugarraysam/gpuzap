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

// Pods merges the pods of every runtime, and fails if any does not answer.
func (rs runtimes) Pods(ctx context.Context) (map[string]gpu.Pod, error) {
	all := map[string]gpu.Pod{}
	for _, r := range rs {
		pods, err := r.Pods(ctx)
		if err != nil {
			return nil, err
		}
		maps.Copy(all, pods)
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
