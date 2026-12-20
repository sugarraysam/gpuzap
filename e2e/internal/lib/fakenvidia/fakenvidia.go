//go:build e2e

// Package fakenvidia reads and sets the test controls of the fake NVIDIA
// driver, roles/fake_nvidia's kernel module, under /proc/fake_nvidia/<minor>,
// and of its nvidia-smi shim.
package fakenvidia

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/sugarraysam/gpuzap/e2e/internal/lib/profile"
	"github.com/sugarraysam/gpuzap/e2e/internal/lib/system"
)

// Resets is how many times the driver reset the GPU of minor.
func Resets(t *testing.T, minor int) int {
	t.Helper()
	n, err := strconv.Atoi(system.ReadTrim(t, fmt.Sprintf("/proc/fake_nvidia/%d/resets", minor)))
	require.NoError(t, err)
	return n
}

// ResetCounts is Resets for every GPU of the profile.
func ResetCounts(t *testing.T) []int {
	t.Helper()
	counts := make([]int, profile.Get().GPUs)
	for i := range counts {
		counts[i] = Resets(t, i)
	}
	return counts
}

// RequireResetOnly checks that exactly the GPUs in reset were reset once since before.
func RequireResetOnly(t *testing.T, before []int, reset ...int) {
	t.Helper()
	want := append([]int(nil), before...)
	for _, i := range reset {
		want[i]++
	}
	require.Equal(t, want, ResetCounts(t))
}

// SetHealth sets the fault of the GPU of minor: ok, unhealthy, broken or fail-reset.
func SetHealth(t *testing.T, minor int, health string) {
	t.Helper()
	require.NoError(t, os.WriteFile(fmt.Sprintf("/proc/fake_nvidia/%d/health", minor), []byte(health), 0o644))
}

// Cards maps each fake GPU's PCI address to the DRM card node nvidia_drm gave it.
func Cards(t *testing.T) map[string]string {
	t.Helper()
	links, err := filepath.Glob("/sys/class/drm/card*/device")
	require.NoError(t, err)
	cards := map[string]string{}
	for _, link := range links {
		target, err := os.Readlink(link)
		require.NoError(t, err)
		if card := filepath.Base(filepath.Dir(link)); !strings.Contains(card, "-") {
			cards[filepath.Base(target)] = card
		}
	}
	return cards
}

// smiState is where the nvidia-smi shim keeps its own test controls (E25).
const smiState = "/run/fake-nvidia-smi"

// SlowResets makes every reset hold its GPU in the drain state for d, until
// the test ends; the cleanup also clears the drain state a killed reset left.
func SlowResets(t *testing.T, d time.Duration) {
	t.Helper()
	require.NoError(t, os.MkdirAll(smiState, 0o755))
	require.NoError(t, os.WriteFile(smiState+"/reset-seconds", []byte(strconv.FormatFloat(d.Seconds(), 'f', -1, 64)), 0o644))
	t.Cleanup(func() {
		require.NoError(t, os.Remove(smiState+"/reset-seconds"))
		require.NoError(t, os.RemoveAll(smiState+"/draining"))
	})
}

// Draining lists the PCI addresses of the GPUs in the drain state: being
// reset, or left there by a reset that was killed.
func Draining(t require.TestingT) []string {
	entries, err := os.ReadDir(smiState + "/draining")
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	require.NoError(t, err)
	var bdfs []string
	for _, e := range entries {
		bdfs = append(bdfs, e.Name())
	}
	return bdfs
}
