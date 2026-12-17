package kind

import (
	"context"
	"fmt"
	"slices"

	"github.com/sugarraysam/gpuzap/gpu"
)

// SystemdUnits are processes outside Kubernetes, each in its systemd unit.
// The UnitManager records each unit it stops, and starts only those.
type SystemdUnits struct{ *Env }

// Classify keeps the vendor's daemons, evicts its StopUnits and blocks any
// other process.
func (u SystemdUnits) Classify(holder gpu.Holder) (Action, bool) {
	policy := u.Host.HolderPolicy()
	switch {
	case holder.Pod != nil || holder.Module != "":
		return "", false
	case VendorDaemon(policy, holder):
		return Keep, true
	case holder.Unit != "" && slices.Contains(policy.StopUnits, holder.Unit):
		return Evict, true
	default:
		return Block, true
	}
}

func (u SystemdUnits) Drain(ctx context.Context, holders []Holder, dryRun bool) error {
	var stopped []string
	for _, holder := range holders {
		if holder.Action != Evict || slices.Contains(stopped, holder.Unit) {
			continue
		}
		stopped = append(stopped, holder.Unit)
		if dryRun {
			u.Log.Info("evicting unit", "unit", holder.Unit, "dry_run", true)
			continue
		}
		u.Log.Info("evicting unit", "unit", holder.Unit)
		if err := u.Host.StopUnit(ctx, holder.Unit); err != nil {
			return fmt.Errorf("stop %s: %w", holder.Unit, err)
		}
	}
	return nil
}

// Undrain starts the StopUnits gpuzap stopped once no GPU stays cordoned:
// started earlier, a daemon would skip the cordoned GPU until restarted.
func (u SystemdUnits) Undrain(ctx context.Context, last bool) error {
	if !last {
		return nil
	}
	for _, unit := range u.Host.HolderPolicy().StopUnits {
		if err := u.Host.StartUnit(ctx, unit); err != nil {
			return fmt.Errorf("start %s: %w", unit, err)
		}
	}
	return nil
}
