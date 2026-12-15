//go:build e2e

package system

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sugarraysam/gpuzap/e2e/internal/lib/gpuzap"
	"github.com/sugarraysam/gpuzap/e2e/internal/lib/profile"
)

// NeedDaemons fails a test the profile gives no NVIDIA host daemons.
func NeedDaemons(t *testing.T) {
	t.Helper()
	p := profile.Get()
	require.True(t, p.Has("nvidia_host_daemons"), "profile %s runs no NVIDIA host daemons", p.Name)
}

// EventuallyDCGMHolds waits until DCGM holds each of gpus.
func EventuallyDCGMHolds(t *testing.T, gpus ...string) {
	t.Helper()
	require.EventuallyWithT(t, func(c *assert.CollectT) {
		for _, gpu := range gpus {
			_, ok := gpuzap.Holders(t, gpu)["nvidia-dcgm.service"]
			require.True(c, ok, "DCGM does not hold %s", gpu)
		}
	}, 30*time.Second, 500*time.Millisecond)
}

// Restore starts a case, and ends it, with every GPU uncordoned and DCGM
// holding them all. It restarts DCGM: one started while a GPU was cordoned
// never opens that GPU, and so many restarts would hit systemd's start limit.
func Restore(t *testing.T) {
	t.Helper()
	restore := func() {
		gpuzap.MustRun(t, "uncordon", "all")
		Systemctl(t, "reset-failed", "nvidia-dcgm.service")
		Systemctl(t, "restart", "nvidia-dcgm.service")
		EventuallyDCGMHolds(t, profile.Get().GPUNames()...)
	}
	restore()
	t.Cleanup(restore)
}
