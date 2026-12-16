/* SPDX-License-Identifier: GPL-2.0 */
#ifndef FAKE_NVIDIA_H
#define FAKE_NVIDIA_H

/* nvidia_dev_get and _put for every GPU, as NVKMS takes them for nvidia-drm. */
void fake_nvidia_drm_get(void);
void fake_nvidia_drm_put(void);

#endif
