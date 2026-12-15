package kind

import (
	"context"
	"time"

	"github.com/sugarraysam/gpuzap/gpu"
)

// Env is what the kinds need from the drain.
type Env struct {
	Host   gpu.Host
	Printf func(format string, args ...any)
	// Pod says what the drain does with a pod's container.
	Pod func(gpu.Pod) Action
	// Grace is how long a pod's container gets to stop.
	Grace func(gpu.Pod) time.Duration
}

// All are the kinds in the order a drain takes them, so workloads stop
// before the monitoring daemons.
func All(env *Env) []Kind {
	return []Kind{Pods{env}, SystemdUnits{env}}
}

func PodName(p gpu.Pod) string {
	return "pod " + p.Namespace + "/" + p.Name + " container " + p.Container
}

func noUndo(context.Context) error { return nil }
