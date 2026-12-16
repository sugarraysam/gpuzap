// Package nvidiadrm knows nvidia-drm, the NVIDIA DRM kernel module, and when
// it holds every NVIDIA GPU from inside the kernel, for vendors/nvidia and the
// emulator alike.
package nvidiadrm

import (
	"github.com/sugarraysam/gpuzap/gpu"
	"github.com/sugarraysam/gpuzap/internal/gate"
)

const Module = "nvidia_drm"

// ResetAware: from 595.44.02 nvidia-drm's NVKMS device opens each GPU
// reset-aware, so the driver's reset no longer counts it (vendors/nvidia ASSUMPTIONS.md N14).
var ResetAware = gate.Gate{
	Name:   "nvidia-drm's hold is reset-aware",
	Since:  gate.MustParse("595.44.02"),
	Source: "https://github.com/NVIDIA/open-gpu-kernel-modules/blob/2c7bfb47060233bda7c37c8065c0ddcac0d3da05/src/nvidia-modeset/kapi/src/nvkms-kapi.c#L948",
}

// Blocks reports whether a reset counts nvidia-drm's hold: loaded with
// modeset on, on a driver before ResetAware (vendors/nvidia ASSUMPTIONS.md N9, N14).
func Blocks(loaded, modeset bool, driver gate.Version) bool {
	return loaded && modeset && !ResetAware.Applies(driver)
}

// Holders is nvidia-drm holding each of files.
func Holders(driver gate.Version, files []gpu.DeviceFile) []gpu.Holder {
	note := ResetAware.Explain(driver) + "; drain with --unload-modules to unload it"
	out := make([]gpu.Holder, 0, len(files))
	for _, f := range files {
		out = append(out, gpu.Holder{Module: Module, Note: note, Path: f.Path})
	}
	return out
}
