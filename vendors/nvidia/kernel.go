package nvidia

import (
	"context"
	"errors"
	"io/fs"
	"strconv"
	"strings"

	"github.com/sugarraysam/gpuzap/gpu"
	"github.com/sugarraysam/gpuzap/internal/nvidiadrm"
)

// kernelHolders finds nvidia-drm holding the GPUs from inside the kernel,
// where no process census sees it.
type kernelHolders struct{ root fs.FS }

func (k kernelHolders) Holders(_ context.Context, files []gpu.DeviceFile) ([]gpu.Holder, error) {
	loaded, modeset, err := k.drm()
	if err != nil {
		return nil, err
	}
	driver, _ := driverVersion(k.root)
	if !nvidiadrm.Blocks(loaded, modeset, driver) {
		return nil, nil
	}
	return nvidiadrm.Holders(driver, files), nil
}

// drm reads whether nvidia-drm is loaded, and with modeset on (ASSUMPTIONS.md N15).
func (k kernelHolders) drm() (loaded, modeset bool, err error) {
	v, err := fs.ReadFile(k.root, "sys/module/"+nvidiadrm.Module+"/parameters/modeset")
	if errors.Is(err, fs.ErrNotExist) {
		_, err := fs.Stat(k.root, "sys/module/"+nvidiadrm.Module)
		return err == nil, false, nil
	}
	if err != nil {
		return false, false, err
	}
	on, _ := strconv.ParseBool(strings.TrimSpace(string(v)))
	return true, on || strings.TrimSpace(string(v)) == "Y", nil
}
