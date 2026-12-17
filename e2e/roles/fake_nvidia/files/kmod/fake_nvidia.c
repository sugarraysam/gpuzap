// SPDX-License-Identifier: GPL-2.0
/*
 * fake_nvidia publishes what gpuzap reads from the NVIDIA driver, with no GPU
 * behind it; e2e/ASSUMPTIONS.md lists what it fakes.
 */
#include <linux/acpi.h>
#include <linux/cdev.h>
#include <linux/device.h>
#include <linux/fs.h>
#include <linux/mm.h>
#include <linux/module.h>
#include <linux/mutex.h>
#include <linux/pci.h>
#include <linux/proc_fs.h>
#include <linux/sched.h>
#include <linux/seq_file.h>
#include <linux/string.h>
#include <linux/uaccess.h>

#include "fake_nvidia.h"

#define NV_MAJOR 195
#define NV_CTL_MINOR 255
#define MAX_GPUS FAKE_NVIDIA_MAX_GPUS

/* The model's PCI id and Model line, from roles/fake_nvidia/vars: E1 to E3. */
static ushort pci_device;
module_param_named(device, pci_device, ushort, 0444);
MODULE_PARM_DESC(device, "PCI device id under vendor 10de");

static char *model_name;
module_param_named(name, model_name, charp, 0444);
MODULE_PARM_DESC(name, "the Model line of the driver's information file");

static int gpus = MAX_GPUS;
module_param(gpus, int, 0444);
MODULE_PARM_DESC(gpus, "number of GPUs, 1 to 8");

static char *version = "580.159.03";
module_param(version, charp, 0444);
MODULE_PARM_DESC(version, "the driver version procfs reports: E16");

struct fake_gpu {
	int minor;
	struct pci_dev *pdev;
	struct page *page;
	char uuid[48];
	atomic_t holders;
	atomic_t kernel_clients;
	unsigned int resets;
	bool unhealthy;
	bool broken;
	bool fail_reset;
};

static struct fake_gpu gpu_tab[MAX_GPUS];
/* The driver's device list, which a probe appends to: E22. */
static int dev_list[MAX_GPUS];
static DEFINE_MUTEX(state_lock);

static struct device *root_dev;
static struct pci_bus *root_bus;
static struct resource bus_range = {
	.name = "fake_nvidia",
	.start = 0,
	.end = 0,
	.flags = IORESOURCE_BUS,
};
#ifdef CONFIG_X86
static struct pci_sysdata sysdata = { .domain = 1, .node = NUMA_NO_NODE };
#else
static int sysdata;
#endif

static dev_t nv_dev = MKDEV(NV_MAJOR, 0);
static bool nv_region;
static struct cdev nv_cdev;
static bool nv_cdev_added;
static struct class *nv_class;
static struct proc_dir_entry *proc_nvidia;
static struct proc_dir_entry *proc_fake;

static int cfg_read(struct pci_bus *bus, unsigned int devfn, int where, int size, u32 *val)
{
	u8 cfg[64] = {};
	u32 v = 0;

	if (PCI_FUNC(devfn) || PCI_SLOT(devfn) >= gpus) {
		PCI_SET_ERROR_RESPONSE(val);
		return PCIBIOS_DEVICE_NOT_FOUND;
	}
	*(__le16 *)&cfg[PCI_VENDOR_ID] = cpu_to_le16(PCI_VENDOR_ID_NVIDIA);
	*(__le16 *)&cfg[PCI_DEVICE_ID] = cpu_to_le16(pci_device);
	cfg[PCI_REVISION_ID] = 0xa1;
	*(__le16 *)&cfg[PCI_CLASS_DEVICE] = cpu_to_le16(PCI_CLASS_DISPLAY_3D);
	cfg[PCI_HEADER_TYPE] = PCI_HEADER_TYPE_NORMAL;
	if (where >= 0 && where + size <= sizeof(cfg))
		memcpy(&v, &cfg[where], size);
	*val = le32_to_cpu((__force __le32)v);
	return PCIBIOS_SUCCESSFUL;
}

static int cfg_write(struct pci_bus *bus, unsigned int devfn, int where, int size, u32 val)
{
	return PCIBIOS_SUCCESSFUL;
}

static struct pci_ops cfg_ops = { .read = cfg_read, .write = cfg_write };

static int nv_open(struct inode *inode, struct file *file)
{
	unsigned int minor = iminor(inode);
	struct fake_gpu *g;

	file->private_data = NULL;
	if (minor == NV_CTL_MINOR)
		return 0;
	if (minor >= gpus)
		return -ENXIO;
	g = &gpu_tab[minor];
	/* A reset tolerates nvidia-persistenced alone: E5. */
	if (strncmp(current->comm, "nvidia-persistenced", TASK_COMM_LEN - 1)) {
		atomic_inc(&g->holders);
		file->private_data = g;
	}
	return 0;
}

static int nv_release(struct inode *inode, struct file *file)
{
	struct fake_gpu *g = file->private_data;

	if (g)
		atomic_dec(&g->holders);
	return 0;
}

static int nv_mmap(struct file *file, struct vm_area_struct *vma)
{
	unsigned int minor = iminor(file_inode(file));

	if (minor >= gpus || vma->vm_end - vma->vm_start != PAGE_SIZE || vma->vm_pgoff)
		return -EINVAL;
	vm_flags_set(vma, VM_DONTEXPAND | VM_DONTDUMP);
	return remap_pfn_range(vma, vma->vm_start, page_to_pfn(gpu_tab[minor].page),
			       PAGE_SIZE, vma->vm_page_prot);
}

static const struct file_operations nv_fops = {
	.owner = THIS_MODULE,
	.open = nv_open,
	.release = nv_release,
	.mmap = nv_mmap,
};

static char *nv_devnode(const struct device *dev, umode_t *mode)
{
	if (mode)
		*mode = 0666;
	return NULL;
}

static int information_show(struct seq_file *m, void *v)
{
	struct fake_gpu *g = m->private;

	/* nv_procfs_read_gpu_info's layout: E4. */
	seq_printf(m, "Model: \t\t %s\n", model_name);
	seq_puts(m, "IRQ:   \t\t 0\n");
	seq_printf(m, "GPU UUID: \t %s\n", g->uuid);
	seq_puts(m, "Video BIOS: \t 00.00.00.00.00\n");
	seq_puts(m, "Bus Type: \t PCIe\n");
	seq_puts(m, "DMA Size: \t 52 bits\n");
	seq_puts(m, "DMA Mask: \t 0xfffffffffffff\n");
	seq_printf(m, "Bus Location: \t %s\n", pci_name(g->pdev));
	seq_printf(m, "Device Minor: \t %d\n", g->minor);
	seq_puts(m, "GPU Firmware: \t N/A\n");
	seq_puts(m, "GPU Excluded:\t No\n");
	return 0;
}

static int resets_show(struct seq_file *m, void *v)
{
	struct fake_gpu *g = m->private;

	mutex_lock(&state_lock);
	seq_printf(m, "%u\n", g->resets);
	mutex_unlock(&state_lock);
	return 0;
}

static int health_show(struct seq_file *m, void *v)
{
	struct fake_gpu *g = m->private;

	mutex_lock(&state_lock);
	seq_puts(m, g->broken ? "broken\n" : g->unhealthy ? "unhealthy\n" : "ok\n");
	mutex_unlock(&state_lock);
	return 0;
}

static int health_open(struct inode *inode, struct file *file)
{
	return single_open(file, health_show, pde_data(inode));
}

static ssize_t health_write(struct file *file, const char __user *ubuf, size_t n, loff_t *pos)
{
	struct fake_gpu *g = pde_data(file_inode(file));
	ssize_t ret = n;
	char buf[16];

	if (n >= sizeof(buf))
		return -EINVAL;
	if (copy_from_user(buf, ubuf, n))
		return -EFAULT;
	buf[n] = '\0';
	mutex_lock(&state_lock);
	if (sysfs_streq(buf, "ok")) {
		g->unhealthy = false;
		g->broken = false;
		g->fail_reset = false;
	} else if (sysfs_streq(buf, "fail-reset")) {
		g->fail_reset = true;
	} else if (sysfs_streq(buf, "unhealthy")) {
		g->unhealthy = true;
	} else if (sysfs_streq(buf, "broken")) {
		g->broken = true;
	} else {
		ret = -EINVAL;
	}
	mutex_unlock(&state_lock);
	return ret;
}

static const struct proc_ops health_ops = {
	.proc_open = health_open,
	.proc_read = seq_read,
	.proc_lseek = seq_lseek,
	.proc_release = single_release,
	.proc_write = health_write,
};

/* A reset probes the GPU again, which moves it to the end of the list: E22. */
static void move_to_end(int minor)
{
	int i, j;

	for (i = 0; i < gpus && dev_list[i] != minor; i++)
		;
	for (j = i; j < gpus - 1; j++)
		dev_list[j] = dev_list[j + 1];
	dev_list[gpus - 1] = minor;
}

static ssize_t reset_write(struct file *file, const char __user *ubuf, size_t n, loff_t *pos)
{
	struct fake_gpu *g = pde_data(file_inode(file));
	ssize_t ret = n;

	mutex_lock(&state_lock);
	/* A reset refuses while the GPU is held, and clears what it can: E5, E6, E17. */
	if (atomic_read(&g->holders) > 0 || atomic_read(&g->kernel_clients) > 0) {
		ret = -EBUSY;
	} else if (g->fail_reset) {
		/* Test control: the next reset fails and changes nothing (E15). */
		g->fail_reset = false;
		ret = -EIO;
	} else {
		g->resets++;
		g->unhealthy = false;
		move_to_end(g->minor);
	}
	mutex_unlock(&state_lock);
	return ret;
}

static const struct proc_ops reset_ops = {
	.proc_write = reset_write,
};

/* From 595.44.02 NVKMS opens each GPU reset-aware, uncounted: E17. */
static bool drm_reset_aware(void)
{
	unsigned int major = 0, minor = 0;

	if (sscanf(version, "%u.%u", &major, &minor) < 2)
		return false;
	return major > 595 || (major == 595 && minor >= 44);
}

void fake_nvidia_drm_get(void)
{
	int i;

	if (drm_reset_aware())
		return;
	for (i = 0; i < gpus; i++)
		atomic_inc(&gpu_tab[i].kernel_clients);
}
EXPORT_SYMBOL_GPL(fake_nvidia_drm_get);

void fake_nvidia_drm_put(void)
{
	int i;

	if (drm_reset_aware())
		return;
	for (i = 0; i < gpus; i++)
		atomic_dec(&gpu_tab[i].kernel_clients);
}
EXPORT_SYMBOL_GPL(fake_nvidia_drm_put);

/* The GPUs' PCI devices in the driver's list order, as nvidia-drm enumerates them: E22. */
int fake_nvidia_devices(struct device **devs)
{
	int i;

	mutex_lock(&state_lock);
	for (i = 0; i < gpus; i++)
		devs[i] = &gpu_tab[dev_list[i]].pdev->dev;
	mutex_unlock(&state_lock);
	return gpus;
}
EXPORT_SYMBOL_GPL(fake_nvidia_devices);

/* nv_procfs_read_version's first line: E16. */
static int version_show(struct seq_file *m, void *v)
{
	seq_printf(m, "NVRM version: NVIDIA UNIX Open Kernel Module for fake  %s  Release Build  (gpuzap-e2e)\n", version);
	seq_puts(m, "GCC version:  none\n");
	return 0;
}

static int create_proc(void)
{
	struct proc_dir_entry *gpus_dir, *dir;
	char name[16];
	int i;

	proc_nvidia = proc_mkdir("driver/nvidia", NULL);
	if (!proc_nvidia)
		return -ENOMEM;
	gpus_dir = proc_mkdir("gpus", proc_nvidia);
	proc_fake = proc_mkdir("fake_nvidia", NULL);
	if (!gpus_dir || !proc_fake || !proc_create_single("version", 0444, proc_nvidia, version_show))
		return -ENOMEM;
	for (i = 0; i < gpus; i++) {
		struct fake_gpu *g = &gpu_tab[i];

		dir = proc_mkdir(pci_name(g->pdev), gpus_dir);
		if (!dir || !proc_create_single_data("information", 0444, dir, information_show, g))
			return -ENOMEM;
		snprintf(name, sizeof(name), "%d", i);
		dir = proc_mkdir(name, proc_fake);
		if (!dir ||
		    !proc_create_single_data("resets", 0444, dir, resets_show, g) ||
		    !proc_create_data("health", 0644, dir, &health_ops, g) ||
		    !proc_create_data("reset", 0200, dir, &reset_ops, g))
			return -ENOMEM;
	}
	return 0;
}

static void remove_proc(void)
{
	proc_remove(proc_fake);
	proc_remove(proc_nvidia);
}

static int create_bus(void)
{
	LIST_HEAD(resources);
	int i;

#if defined(CONFIG_ARM64) && defined(CONFIG_ACPI)
	/* With ACPI, arm64 reads a root bus's sysdata as a pci_config_window. */
	if (!acpi_disabled) {
		pr_err("fake_nvidia: boot arm64 with ACPI off (QEMU -machine virt,acpi=off)\n");
		return -ENODEV;
	}
#endif
	root_dev = root_device_register("fake_nvidia");
	if (IS_ERR(root_dev))
		return PTR_ERR(root_dev);
	pci_add_resource(&resources, &bus_range);
	pci_lock_rescan_remove();
	root_bus = pci_scan_root_bus(root_dev, 0, &cfg_ops, &sysdata, &resources);
	if (root_bus)
		pci_bus_add_devices(root_bus);
	pci_unlock_rescan_remove();
	if (!root_bus) {
		pci_free_resource_list(&resources);
		return -ENODEV;
	}
	for (i = 0; i < gpus; i++) {
		gpu_tab[i].pdev = pci_get_slot(root_bus, PCI_DEVFN(i, 0));
		if (!gpu_tab[i].pdev)
			return -ENODEV;
	}
	return 0;
}

static void remove_bus(void)
{
	int i;

	for (i = 0; i < gpus; i++)
		pci_dev_put(gpu_tab[i].pdev);
	if (root_bus) {
		pci_lock_rescan_remove();
		pci_stop_root_bus(root_bus);
		pci_remove_root_bus(root_bus);
		pci_unlock_rescan_remove();
	}
	if (!IS_ERR_OR_NULL(root_dev))
		root_device_unregister(root_dev);
}

static int create_devices(void)
{
	int i, err;

	err = register_chrdev_region(nv_dev, NV_CTL_MINOR + 1, "fake_nvidia");
	if (err)
		return err;
	nv_region = true;
	cdev_init(&nv_cdev, &nv_fops);
	err = cdev_add(&nv_cdev, nv_dev, NV_CTL_MINOR + 1);
	if (err)
		return err;
	nv_cdev_added = true;
	nv_class = class_create("fake_nvidia");
	if (IS_ERR(nv_class))
		return PTR_ERR(nv_class);
	nv_class->devnode = nv_devnode;
	for (i = 0; i < gpus; i++)
		if (IS_ERR(device_create(nv_class, NULL, MKDEV(NV_MAJOR, i), NULL, "nvidia%d", i)))
			return -ENOMEM;
	if (IS_ERR(device_create(nv_class, NULL, MKDEV(NV_MAJOR, NV_CTL_MINOR), NULL, "nvidiactl")))
		return -ENOMEM;
	return 0;
}

static void remove_devices(void)
{
	int i;

	if (!IS_ERR_OR_NULL(nv_class)) {
		for (i = 0; i < gpus; i++)
			device_destroy(nv_class, MKDEV(NV_MAJOR, i));
		device_destroy(nv_class, MKDEV(NV_MAJOR, NV_CTL_MINOR));
		class_destroy(nv_class);
	}
	if (nv_cdev_added)
		cdev_del(&nv_cdev);
	if (nv_region)
		unregister_chrdev_region(nv_dev, NV_CTL_MINOR + 1);
}

static void free_pages_all(void)
{
	int i;

	for (i = 0; i < gpus; i++)
		if (gpu_tab[i].page)
			__free_page(gpu_tab[i].page);
}

static int __init fake_nvidia_init(void)
{
	int i, err;

	if (!pci_device || !model_name || gpus < 1 || gpus > MAX_GPUS)
		return -EINVAL;
	for (i = 0; i < gpus; i++) {
		gpu_tab[i].minor = i;
		dev_list[i] = i;
		atomic_set(&gpu_tab[i].holders, 0);
		atomic_set(&gpu_tab[i].kernel_clients, 0);
		snprintf(gpu_tab[i].uuid, sizeof(gpu_tab[i].uuid),
			 "GPU-fa4e%04x-0000-4000-8000-%012x", pci_device, i);
		gpu_tab[i].page = alloc_page(GFP_KERNEL | __GFP_ZERO);
		if (!gpu_tab[i].page) {
			free_pages_all();
			return -ENOMEM;
		}
	}
	err = create_bus();
	if (err)
		goto out_bus;
	err = create_proc();
	if (err)
		goto out_proc;
	err = create_devices();
	if (err)
		goto out_devices;
	pr_info("fake_nvidia: %d x %s on PCI domain %04x\n", gpus, model_name,
		pci_domain_nr(root_bus));
	return 0;

out_devices:
	remove_devices();
out_proc:
	remove_proc();
out_bus:
	remove_bus();
	free_pages_all();
	return err;
}

static void __exit fake_nvidia_exit(void)
{
	remove_devices();
	remove_proc();
	remove_bus();
	free_pages_all();
}

module_init(fake_nvidia_init);
module_exit(fake_nvidia_exit);
MODULE_DESCRIPTION("The procfs, sysfs and device files of the NVIDIA driver, for gpuzap's e2e tests");
MODULE_LICENSE("GPL");
