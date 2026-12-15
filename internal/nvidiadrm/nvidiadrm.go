// Package nvidiadrm knows nvidia-drm, the NVIDIA DRM kernel module, for
// vendors/nvidia and the emulator alike.
package nvidiadrm

import "github.com/sugarraysam/gpuzap/internal/gate"

// ResetAware: from 595.44.02 nvidia-drm's NVKMS device opens each GPU
// reset-aware, so the driver's reset no longer counts it (vendors/nvidia ASSUMPTIONS.md N14).
var ResetAware = gate.Gate{
	Name:   "nvidia-drm's hold is reset-aware",
	Since:  gate.MustParse("595.44.02"),
	Source: "https://github.com/NVIDIA/open-gpu-kernel-modules/blob/2c7bfb47060233bda7c37c8065c0ddcac0d3da05/src/nvidia-modeset/kapi/src/nvkms-kapi.c#L948",
}
