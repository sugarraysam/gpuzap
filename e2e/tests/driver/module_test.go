//go:build e2e

package driver

import (
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/sugarraysam/gpuzap/e2e/internal/lib/fakenvidia"
	"github.com/sugarraysam/gpuzap/e2e/internal/lib/gpuzap"
	"github.com/sugarraysam/gpuzap/e2e/internal/lib/profile"
	"github.com/sugarraysam/gpuzap/e2e/internal/lib/system"
	"github.com/sugarraysam/gpuzap/internal/schema"
)

const modeset = "/sys/module/nvidia_drm/parameters/modeset"

// loadNvidiaDRM ends each case with nvidia_drm loaded, as the profile set it up.
func loadNvidiaDRM(t *testing.T) {
	t.Helper()
	restore := func() {
		gpuzap.MustRun(t, "uncordon", "all")
		if _, err := os.Stat("/sys/module/nvidia_drm"); err == nil {
			return
		}
		out, err := exec.Command("modprobe", "nvidia_drm").CombinedOutput()
		require.NoError(t, err, string(out))
	}
	restore()
	t.Cleanup(restore)
}

func TestKernelModule(t *testing.T) {
	p := profile.Get()
	require.True(t, p.NvidiaDRM, "profile %s loads no nvidia_drm", p.Name)
	gate := map[string]string{"580.159.03": "false", "595.44.02": "true"}[p.Driver]
	require.NotEmpty(t, gate, "no case for driver %q", p.Driver)

	t.Run("get host shows the driver and whether nvidia-drm's hold is reset-aware", func(t *testing.T) {
		out := gpuzap.MustRun(t, "get", "host")
		require.Contains(t, out, "nvidia "+p.Driver)
		_, gates, ok := strings.Cut(out, "GATE")
		require.True(t, ok, out)
		found := false
		for _, row := range gpuzap.Rows(t, "GATE"+gates) {
			if row["GATE"] == "nvidia-drm's hold is reset-aware" {
				found = true
				require.Equal(t, gate, row["APPLIES"])
			}
		}
		require.True(t, found, "no nvidia-drm gate in\n%s", out)
	})

	if gate == "true" {
		t.Run("nvidia_drm stays loaded and the reset goes through", func(t *testing.T) {
			loadNvidiaDRM(t)
			gpuzap.MustRun(t, "drain", "gpu0")
			before := fakenvidia.ResetCounts(t)
			out := gpuzap.MustRun(t, "reset", "gpu0")
			require.NotContains(t, out, "unloading kernel module")
			fakenvidia.RequireResetOnly(t, before, 0)
			require.Equal(t, "Y", system.ReadTrim(t, modeset))
		})
		t.Run("reset --drain leaves nvidia_drm loaded", func(t *testing.T) {
			loadNvidiaDRM(t)
			before := fakenvidia.ResetCounts(t)
			out, err := gpuzap.Run(t, "reset", "gpu0", "--drain")
			require.Equal(t, 0, gpuzap.ExitCode(t, err), out)
			require.NotContains(t, out, "unloading kernel module")
			fakenvidia.RequireResetOnly(t, before, 0)
			require.Equal(t, "Y", system.ReadTrim(t, modeset))
			require.Equal(t, "Ready", gpuzap.Status(t, "gpu0"))
		})
		return
	}

	t.Run("a drain refuses nvidia_drm's hold and names the way out", func(t *testing.T) {
		loadNvidiaDRM(t)
		before := fakenvidia.ResetCounts(t)
		out, err := gpuzap.Run(t, "drain", "gpu0")
		require.Error(t, err)
		require.Contains(t, out, "gpu0 held by kernel module nvidia_drm")
		require.Contains(t, out, "--unload-modules")
		out, err = gpuzap.Run(t, "reset", "gpu0")
		require.Error(t, err)
		require.Contains(t, out, "nvidia_drm")
		fakenvidia.RequireResetOnly(t, before)
		require.Contains(t, gpuzap.Status(t, "gpu0"), "Cordoned")
	})

	t.Run("drain --unload-modules unloads nvidia_drm, and the last uncordon loads it again", func(t *testing.T) {
		loadNvidiaDRM(t)
		out := gpuzap.MustRun(t, "drain", "gpu0", "--unload-modules")
		require.Contains(t, out, `msg="unloading kernel module" module=nvidia_drm`)
		require.NoFileExists(t, modeset, "the drain unloads nvidia_drm")
		require.True(t, unloadedByGpuzap(t), "gpuzap records the unload")
		before := fakenvidia.ResetCounts(t)
		gpuzap.MustRun(t, "reset", "gpu0")
		fakenvidia.RequireResetOnly(t, before, 0)
		gpuzap.MustRun(t, "uncordon", "gpu0")
		require.Equal(t, "Y", system.ReadTrim(t, modeset), "nvidia_drm is back with modeset on")
		require.NoFileExists(t, gpuzap.StateFile, "nothing left to record")
	})
	t.Run("reset --drain", func(t *testing.T) {
		tests := []struct {
			name       string
			health     string
			args       []string
			wantCode   int
			wantOut    string
			wantReset  []int
			wantLoaded bool
			wantStatus string
		}{
			{
				name:       "refuses nvidia_drm's hold and reopens the GPU",
				wantCode:   3,
				wantOut:    "--unload-modules",
				wantLoaded: true,
				wantStatus: "Ready",
			},
			{
				name:       "with --unload-modules, unloads nvidia_drm, resets and loads it again",
				args:       []string{"--unload-modules"},
				wantOut:    `msg="unloading kernel module" module=nvidia_drm`,
				wantReset:  []int{0},
				wantLoaded: true,
				wantStatus: "Ready",
			},
			{
				name:       "a failed reset keeps nvidia_drm out while the GPU stays cordoned",
				health:     "fail-reset",
				args:       []string{"--unload-modules"},
				wantCode:   4,
				wantStatus: "Ready,Cordoned",
			},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				loadNvidiaDRM(t)
				t.Cleanup(func() { fakenvidia.SetHealth(t, 0, "ok") })
				if tt.health != "" {
					fakenvidia.SetHealth(t, 0, tt.health)
				}
				before := fakenvidia.ResetCounts(t)

				out, err := gpuzap.Run(t, append([]string{"reset", "gpu0", "--drain"}, tt.args...)...)
				require.Equal(t, tt.wantCode, gpuzap.ExitCode(t, err), out)
				require.Contains(t, out, tt.wantOut)
				fakenvidia.RequireResetOnly(t, before, tt.wantReset...)
				require.Equal(t, tt.wantStatus, gpuzap.Status(t, "gpu0"))
				if tt.wantLoaded {
					require.Equal(t, "Y", system.ReadTrim(t, modeset), "nvidia_drm is loaded with modeset on")
					require.NoFileExists(t, gpuzap.StateFile, "nothing left to record")
				} else {
					require.NoFileExists(t, modeset, "nvidia_drm stays out until the last uncordon")
					require.True(t, unloadedByGpuzap(t), "gpuzap records the unload")
				}
			})
		}
	})
	t.Run("a reset GPU gets the last DRM nodes when the last uncordon loads nvidia_drm again", func(t *testing.T) {
		loadNvidiaDRM(t)
		addr := pciAddresses(t)
		before := cardOrder(t, addr)
		gpuzap.MustRun(t, "drain", "gpu1", "--unload-modules")
		gpuzap.MustRun(t, "reset", "gpu1")
		gpuzap.MustRun(t, "uncordon", "gpu1")
		want := append(slices.DeleteFunc(slices.Clone(before), func(a string) bool { return a == addr["gpu1"] }), addr["gpu1"])
		require.Equal(t, want, cardOrder(t, addr), "/dev/nvidiaN stays, /dev/dri renumbers (vendors/nvidia N12)")
	})
}

// pciAddresses maps each GPU's name to its PCI address.
func pciAddresses(t *testing.T) map[string]string {
	t.Helper()
	var gpus []struct {
		Name       string `json:"name"`
		PCIAddress string `json:"pci_address"`
	}
	gpuzap.JSON(t, &gpus, "get", "gpus")
	out := map[string]string{}
	for _, g := range gpus {
		out[g.Name] = g.PCIAddress
	}
	return out
}

// cardOrder lists the GPUs' PCI addresses by their DRM card number.
func cardOrder(t *testing.T, addr map[string]string) []string {
	t.Helper()
	cards := fakenvidia.Cards(t)
	var order []string
	for _, a := range addr {
		require.Contains(t, cards, a, "nvidia_drm gives every GPU a card")
		order = append(order, a)
	}
	number := func(a string) int {
		n, err := strconv.Atoi(strings.TrimPrefix(cards[a], "card"))
		require.NoError(t, err)
		return n
	}
	slices.SortFunc(order, func(a, b string) int { return number(a) - number(b) })
	return order
}

func unloadedByGpuzap(t *testing.T) bool {
	t.Helper()
	return slices.ContainsFunc(gpuzap.State(t).Modules, func(m schema.Module) bool { return m.Name == "nvidia_drm" })
}
