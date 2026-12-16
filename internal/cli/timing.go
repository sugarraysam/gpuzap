package cli

import (
	"context"
	"log/slog"
	"time"

	"github.com/sugarraysam/gpuzap/drain"
	"github.com/sugarraysam/gpuzap/gpu"
)

// timings collects how long each phase of a drain or reset took.
type timings struct {
	start  time.Time
	phases []any
	failed string
}

func timeRun(h *drain.Helper) *timings {
	t := &timings{start: time.Now()}
	h.Observer = drain.PhaseFunc(func(ctx context.Context, p drain.Phase, _ []gpu.Device) (context.Context, func(error)) {
		start := time.Now()
		h.Log.Debug("phase started", "phase", p)
		return ctx, func(err error) {
			took := time.Since(start).Round(time.Millisecond)
			t.phases = append(t.phases, slog.Duration(string(p), took))
			if err != nil {
				t.failed = string(p)
				h.Log.Debug("phase failed", "phase", p, "took", took, "err", err)
				return
			}
			h.Log.Debug("phase ended", "phase", p, "took", took)
		}
	})
	return t
}

func (t *timings) log(l *slog.Logger) {
	if len(t.phases) == 0 {
		return
	}
	attrs := []any{"total", time.Since(t.start).Round(time.Millisecond), slog.Group("phases", t.phases...)}
	if t.failed != "" {
		attrs = append(attrs, "failed", t.failed)
	}
	l.Info("took", attrs...)
}
