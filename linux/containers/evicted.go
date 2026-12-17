package containers

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/google/renameio/v2"

	"github.com/sugarraysam/gpuzap/gpu"
)

// DefaultEvictedDir is on tmpfs: a reboot restarts every pod anyway.
const DefaultEvictedDir = "/run/gpuzap/evicted"

// Evicted records each pod container gpuzap stops under Dir, so that once no
// GPU is cordoned it restarts only those.
type Evicted struct {
	// Dir holds one file per pod container; empty means DefaultEvictedDir.
	Dir string
	// Held lists the device files a container holds. When set, Stop records
	// them and Restart leaves running a container that holds them all again.
	Held func(ctx context.Context, container string) ([]string, error)
}

type record struct {
	gpu.Pod
	Held []string `json:",omitempty"`
}

func (e Evicted) dir() string { return cmp.Or(e.Dir, DefaultEvictedDir) }

// The kubelet names a container's restarts the same, so the pod's UID and the
// container's name find its next container.
func key(p gpu.Pod) string { return p.UID + "_" + p.Container }

// Stop records the pod of container id and grace, then stops it.
func (e Evicted) Stop(ctx context.Context, r Runtime, id string, grace time.Duration) error {
	pods, err := r.Pods(ctx)
	if err != nil {
		return err
	}
	if p := lookup(pods, id); p != nil {
		p.Labels, p.GracePeriod = nil, grace
		rec := record{Pod: *p}
		if e.Held != nil {
			if rec.Held, err = e.Held(ctx, id); err != nil {
				return err
			}
		}
		data, err := json.Marshal(rec)
		if err != nil {
			return err
		}
		if err := os.MkdirAll(e.dir(), 0o750); err != nil {
			return err
		}
		if err := renameio.WriteFile(filepath.Join(e.dir(), key(*p)), data, 0o600); err != nil {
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
	entries, err := os.ReadDir(e.dir())
	if errors.Is(err, fs.ErrNotExist) || err == nil && len(entries) == 0 {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	running, err := r.Pods(ctx)
	if err != nil {
		return nil, err
	}
	var (
		restarted []gpu.Pod
		errs      []error
	)
	for _, entry := range entries {
		path := filepath.Join(e.dir(), entry.Name())
		data, err := os.ReadFile(path)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		var rec record
		if err := json.Unmarshal(data, &rec); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", path, err))
			continue
		}
		p := rec.Pod
		stopped, found := true, false
		for id, now := range running {
			if key(now) != key(p) {
				continue
			}
			found = true
			if e.reopened(ctx, id, rec.Held) {
				now.Reopened = true
				restarted = append(restarted, now)
				continue
			}
			if err := r.StopContainer(ctx, id, p.GracePeriod); err != nil {
				errs = append(errs, err)
				stopped = false
				continue
			}
			restarted = append(restarted, now)
		}
		if !found {
			p.Waiting = true
			restarted = append(restarted, p)
		}
		if stopped {
			errs = append(errs, os.Remove(path))
		}
	}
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
