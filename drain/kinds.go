package drain

import (
	"cmp"
	"context"
	"time"

	"github.com/sugarraysam/gpuzap/drain/internal/kind"
	"github.com/sugarraysam/gpuzap/gpu"
)

func (h Helper) env() *kind.Env {
	return &kind.Env{
		Host:          h.Host,
		Printf:        h.printf,
		Pod:           func(p gpu.Pod) kind.Action { return kind.Action(h.Pods.classify(p)) },
		Grace:         func(p gpu.Pod) time.Duration { return cmp.Or(h.GracePeriod, p.GracePeriod, DefaultGracePeriod) },
		UnloadModules: h.UnloadModules,
	}
}

// classified is what holds some devices, each holder with its kind.
type classified struct {
	kinds   []kind.Kind
	holders []kind.Holder
}

// holders finds what holds the devices, and classifies each holder once.
func (h Helper) holders(ctx context.Context, devices []gpu.Device) (classified, error) {
	found, err := h.Host.Holders(ctx, files(devices))
	if err != nil {
		return classified{}, err
	}
	kinds := kind.All(h.env())
	return classified{kinds: kinds, holders: kind.Classify(kinds, found)}, nil
}

// Classify says what a drain does with a holder: vendor daemons stay, evictable
// units and the pods Pods evicts stop, and anything else blocks the drain.
func (h Helper) Classify(holder gpu.Holder) Action {
	return Action(kind.Classify(kind.All(h.env()), []gpu.Holder{holder})[0].Action)
}
