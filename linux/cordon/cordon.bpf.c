//go:build ignore

// SPDX-License-Identifier: (MIT OR GPL-2.0-only)
#include <linux/bpf.h>
#include <asm-generic/errno-base.h>
#include <bpf/bpf_helpers.h>

struct device {
	__u32 major;
	__u32 minor;
};

// The value is when the cordon lapses, in bpf_ktime_get_boot_ns() time, or 0
// for never: a run that dies stops renewing its lease and the device reopens.
struct {
	__uint(type, BPF_MAP_TYPE_HASH);
	__uint(max_entries, 1024);
	__type(key, struct device);
	__type(value, __u64);
} cordoned SEC(".maps");

// Cgroup ids whose processes are let through, valued as in cordoned: gpuzap's
// own reset (0), and the daemons a reset keeps (a lease gpuzap renews).
struct {
	__uint(type, BPF_MAP_TYPE_HASH);
	__uint(max_entries, 64);
	__type(key, __u64);
	__type(value, __u64);
} exempt SEC(".maps");

static __always_inline int live(__u64 *lapses)
{
	if (!lapses)
		return 0;
	__u64 at = *lapses;
	return at == 0 || bpf_ktime_get_boot_ns() < at;
}

// Only opens are gated: a container runtime must still be able to mknod the
// device into a new container that lists it.
static __always_inline int is_cordoned(struct bpf_cgroup_dev_ctx *ctx)
{
	if ((ctx->access_type & 0xffff) != BPF_DEVCG_DEV_CHAR)
		return 0;
	if (!((ctx->access_type >> 16) & (BPF_DEVCG_ACC_READ | BPF_DEVCG_ACC_WRITE)))
		return 0;
	struct device dev = { .major = ctx->major, .minor = ctx->minor };
	return live(bpf_map_lookup_elem(&cordoned, &dev));
}

// Opening a cordoned character device fails with EBUSY: try again later.
SEC("cgroup/dev")
int cordon(struct bpf_cgroup_dev_ctx *ctx)
{
	if (!is_cordoned(ctx))
		return 1;
	__u64 cgroup = bpf_get_current_cgroup_id();
	if (live(bpf_map_lookup_elem(&exempt, &cgroup)))
		return 1;
	bpf_set_retval(-EBUSY);
	return 0;
}

// The kernel needs a GPL-compatible string for BTF access and bpf_seq_write;
// the MIT half keeps the source usable in this Apache-2.0 project.
char LICENSE[] SEC("license") = "Dual MIT/GPL";
