// SPDX-License-Identifier: GPL-2.0
/*
 * nvidia_drm stands in for nvidia-drm: loaded with modeset=1 it holds every
 * fake GPU from inside the kernel, as NVKMS does, with no process to show for
 * it: E17.
 */
#include <linux/module.h>

#include "fake_nvidia.h"

static bool modeset;
module_param(modeset, bool, 0400);
MODULE_PARM_DESC(modeset, "hold every GPU, as nvidia-drm's kernel modesetting does");

static int __init nvidia_drm_init(void)
{
	if (modeset)
		fake_nvidia_drm_get();
	return 0;
}

static void __exit nvidia_drm_exit(void)
{
	if (modeset)
		fake_nvidia_drm_put();
}

module_init(nvidia_drm_init);
module_exit(nvidia_drm_exit);
MODULE_DESCRIPTION("nvidia-drm's hold on every GPU, for gpuzap's e2e tests");
MODULE_LICENSE("GPL");
