//go:build e2e

package driver

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"

	"github.com/sugarraysam/gpuzap/e2e/internal/lib/gpuzap"
	"github.com/sugarraysam/gpuzap/e2e/internal/lib/profile"
	"github.com/sugarraysam/gpuzap/e2e/internal/lib/system"
)

// nvidiaModels is what each model a profile names looks like on a real host,
// and the model gpuzap shows for it: the driver's, unless it says Unknown (E21).
var nvidiaModels = map[string]struct {
	pciDevice string
	name      string
}{
	"h100-sxm5-80gb": {pciDevice: "0x2330", name: "NVIDIA H100 80GB HBM3"},
	"h200-sxm-141gb": {pciDevice: "0x2335", name: "NVIDIA H200"},
	"b200":           {pciDevice: "0x2901", name: "NVIDIA B200"},
	"b300-sxm6":      {pciDevice: "0x3182", name: "NVIDIA B300 SXM6"},
}

func TestDiscover(t *testing.T) {
	require.Equal(t, "nvidia", profile.Get().Vendor)
	model, ok := nvidiaModels[profile.Get().Model]
	require.True(t, ok, "no expectations for model %q", profile.Get().Model)

	for _, args := range []string{"get gpus", "--vendor nvidia get gpus"} {
		t.Run(args, func(t *testing.T) {
			gpus := gpuzap.Rows(t, gpuzap.MustRun(t, strings.Fields(args)...))
			require.Len(t, gpus, profile.Get().GPUs)
			for i, g := range gpus {
				require.Equal(t, fmt.Sprintf("gpu%d", i), g["NAME"])
				require.Equal(t, "Ready", g["STATUS"])
				require.Equal(t, model.name, g["MODEL"])
				require.Equal(t, g["PCI ADDRESS"], g["RESET GROUP"], "HGX Hopper and Blackwell reset one GPU alone")
				sysfs := "/sys/bus/pci/devices/" + g["PCI ADDRESS"]
				require.Equal(t, "0x10de", system.ReadTrim(t, filepath.Join(sysfs, "vendor")))
				require.Equal(t, model.pciDevice, system.ReadTrim(t, filepath.Join(sysfs, "device")))
			}
		})
	}

	files := map[string]uint32{"/dev/nvidiactl": 255}
	for i := range profile.Get().GPUs {
		files[fmt.Sprintf("/dev/nvidia%d", i)] = uint32(i)
	}
	for path, minor := range files {
		t.Run(path, func(t *testing.T) {
			var st unix.Stat_t
			require.NoError(t, unix.Stat(path, &st))
			require.Equal(t, uint32(unix.S_IFCHR), st.Mode&unix.S_IFMT)
			require.Equal(t, uint32(195), unix.Major(st.Rdev))
			require.Equal(t, minor, unix.Minor(st.Rdev))
		})
	}
}
