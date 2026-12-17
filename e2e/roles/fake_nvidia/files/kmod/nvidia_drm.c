// SPDX-License-Identifier: GPL-2.0
/*
 * nvidia_drm stands in for nvidia-drm. It registers a DRM device, card and
 * render node, for each fake GPU in the driver's list order, whatever
 * modeset is: E22. Loaded with modeset=1 it also holds every fake GPU from
 * inside the kernel, as NVKMS does, with no process to show for it: E17.
 */
#include <linux/err.h>
#include <linux/module.h>

#include <drm/drm_drv.h>
#include <drm/drm_file.h>
#include <drm/drm_ioctl.h>

#include "fake_nvidia.h"

static bool modeset;
module_param(modeset, bool, 0400);
MODULE_PARM_DESC(modeset, "hold every GPU, as nvidia-drm's kernel modesetting does");

static const struct file_operations nv_drm_fops = {
	.owner = THIS_MODULE,
	.open = drm_open,
	.release = drm_release,
	.unlocked_ioctl = drm_ioctl,
};

static const struct drm_driver nv_drm_driver = {
	.driver_features = DRIVER_RENDER,
	.fops = &nv_drm_fops,
	.name = "nvidia-drm",
	.desc = "fake NVIDIA DRM driver for gpuzap's e2e tests",
};

static struct drm_device *drm_devs[FAKE_NVIDIA_MAX_GPUS];
static int ndrm;

static void unregister_all(void)
{
	while (ndrm > 0) {
		ndrm--;
		drm_dev_unregister(drm_devs[ndrm]);
		drm_dev_put(drm_devs[ndrm]);
	}
}

static int __init nvidia_drm_init(void)
{
	struct device *devs[FAKE_NVIDIA_MAX_GPUS];
	int i, n, err;

	n = fake_nvidia_devices(devs);
	for (i = 0; i < n; i++) {
		struct drm_device *dev = drm_dev_alloc(&nv_drm_driver, devs[i]);

		if (IS_ERR(dev)) {
			unregister_all();
			return PTR_ERR(dev);
		}
		err = drm_dev_register(dev, 0);
		if (err) {
			drm_dev_put(dev);
			unregister_all();
			return err;
		}
		drm_devs[ndrm++] = dev;
	}
	if (modeset)
		fake_nvidia_drm_get();
	return 0;
}

static void __exit nvidia_drm_exit(void)
{
	if (modeset)
		fake_nvidia_drm_put();
	unregister_all();
}

module_init(nvidia_drm_init);
module_exit(nvidia_drm_exit);
MODULE_DESCRIPTION("nvidia-drm's DRM devices and hold on every GPU, for gpuzap's e2e tests");
MODULE_LICENSE("GPL");
