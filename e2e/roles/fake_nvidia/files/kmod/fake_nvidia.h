/* SPDX-License-Identifier: GPL-2.0 */
#ifndef FAKE_NVIDIA_H
#define FAKE_NVIDIA_H

#include <linux/device.h>

/* nvidia_dev_get and _put for every GPU, as NVKMS takes them for nvidia-drm. */
void fake_nvidia_drm_get(void);
void fake_nvidia_drm_put(void);

#define FAKE_NVIDIA_MAX_GPUS 8

int fake_nvidia_devices(struct device **devs);

#endif
