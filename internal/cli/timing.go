package cli

import (
	"context"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/sugarraysam/gpuzap/drain"
	"github.com/sugarraysam/gpuzap/gpu"
)

// timings collects how long each phase of a drain or reset took.
type timings struct {
	start  time.Time
	phases []string
}

func timeRun(h *drain.Helper) *timings {
	t := &timings{start: time.Now()}
	h.Observer = drain.PhaseFunc(func(ctx context.Context, p drain.Phase, _ []gpu.Device) (context.Context, func(error)) {
		start := time.Now()
		return ctx, func(err error) {
			s := string(p) + " " + time.Since(start).Round(time.Millisecond).String()
			if err != nil {
				s += " (failed)"
			}
			t.phases = append(t.phases, s)
		}
	})
	return t
}

func (t *timings) print(w io.Writer) {
	if len(t.phases) > 0 {
		fmt.Fprintf(w, "took %s: %s\n", time.Since(t.start).Round(time.Millisecond), strings.Join(t.phases, ", "))
	}
}
