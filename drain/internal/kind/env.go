package kind

import (
	"log/slog"
	"time"

	"github.com/sugarraysam/gpuzap/gpu"
)

// Env is what the kinds need from the drain.
type Env struct {
	Host gpu.Host
	Log  *slog.Logger
	// Pod says what the drain does with a pod's container.
	Pod func(gpu.Pod) Action
	// Grace is how long a pod's container gets to stop.
	Grace func(gpu.Pod) time.Duration
	// UnloadModules lets a drain unload the vendor's UnloadModules.
	UnloadModules bool
}

// All are the kinds in the order a drain takes them, so workloads stop
// before the monitoring daemons.
func All(env *Env) []Kind {
	return []Kind{Pods{env}, SystemdUnits{env}, KernelModules{env}}
}

func podAttrs(p gpu.Pod) []any {
	return []any{"pod", p.Namespace + "/" + p.Name, "container", p.Container}
}

func PodName(p gpu.Pod) string {
	return "pod " + p.Namespace + "/" + p.Name + " container " + p.Container
}
