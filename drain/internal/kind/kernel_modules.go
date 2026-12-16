package kind

import (
	"context"
	"fmt"
	"slices"

	"github.com/sugarraysam/gpuzap/gpu"
)

// KernelModules are kernel modules that hold the GPUs without a process.
// Unloading one takes it from every GPU of the host.
type KernelModules struct{ *Env }

// Classify evicts the vendor's UnloadModules when the drain allows it, and
// blocks any other module.
func (m KernelModules) Classify(holder gpu.Holder) (Action, bool) {
	switch {
	case holder.Module == "":
		return "", false
	case m.UnloadModules && slices.Contains(m.Host.HolderPolicy().UnloadModules, holder.Module):
		return Evict, true
	default:
		return Block, true
	}
}

func (m KernelModules) Drain(ctx context.Context, holders []Holder, dryRun bool) error {
	var unloaded []string
	for _, holder := range holders {
		if holder.Action != Evict || slices.Contains(unloaded, holder.Module) {
			continue
		}
		unloaded = append(unloaded, holder.Module)
		if dryRun {
			m.Log.Info("unloading kernel module", "module", holder.Module, "dry_run", true)
			continue
		}
		m.Log.Info("unloading kernel module", "module", holder.Module)
		if err := m.Host.UnloadModule(ctx, holder.Module); err != nil {
			return fmt.Errorf("unload %s: %w", holder.Module, err)
		}
	}
	return nil
}

// Undrain loads the modules gpuzap unloaded once no GPU stays cordoned:
// loaded earlier, one would hold the GPUs still drained again.
func (m KernelModules) Undrain(ctx context.Context, last bool) error {
	if !last {
		return nil
	}
	for _, name := range m.Host.HolderPolicy().UnloadModules {
		if err := m.Host.LoadModule(ctx, name); err != nil {
			return fmt.Errorf("load %s: %w", name, err)
		}
	}
	return nil
}
