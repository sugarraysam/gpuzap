//go:build ignore

// SPDX-License-Identifier: (MIT OR GPL-2.0-only)
#include <linux/bpf.h>

// Only the kernel fields these programs read. CO-RE relocates each access
// against the running kernel's BTF, so the layout here doesn't matter.
#pragma clang attribute push(__attribute__((preserve_access_index)), apply_to = record)
struct inode {
	__u16 i_mode;
	__u32 i_rdev;
};
struct file {
	struct inode *f_inode;
};
struct task_struct {
	int tgid;
};
struct vm_area_struct {
	struct file *vm_file;
};
struct seq_file;
struct bpf_iter_meta {
	struct seq_file *seq;
};
struct bpf_iter__task_file {
	struct bpf_iter_meta *meta;
	struct task_struct *task;
	__u32 fd;
	struct file *file;
};
struct bpf_iter__task_vma {
	struct bpf_iter_meta *meta;
	struct task_struct *task;
	struct vm_area_struct *vma;
};
#pragma clang attribute pop

#include <bpf/bpf_helpers.h>

#define S_IFMT 0170000
#define S_IFCHR 0020000

// Keys are device numbers in the kernel's encoding: major << 20 | minor.
struct {
	__uint(type, BPF_MAP_TYPE_HASH);
	__uint(max_entries, 1024);
	__type(key, __u32);
	__type(value, __u8);
} wanted SEC(".maps");

struct record {
	__u32 pid;
	__u32 dev;
};
const struct record *unused __attribute__((unused)); // emits record's BTF for bpf2go

static __always_inline void report(struct bpf_iter_meta *meta, struct task_struct *task,
				   struct file *file)
{
	struct inode *inode = file->f_inode;
	if (!inode || (inode->i_mode & S_IFMT) != S_IFCHR)
		return;
	__u32 dev = inode->i_rdev;
	if (!bpf_map_lookup_elem(&wanted, &dev))
		return;
	struct record r = { .pid = task->tgid, .dev = dev };
	bpf_seq_write(meta->seq, &r, sizeof(r));
}

// Every open file of every process, matched by device number, not path.
SEC("iter/task_file")
int task_file(struct bpf_iter__task_file *ctx)
{
	struct task_struct *task = ctx->task;
	struct file *file = ctx->file;
	if (task && file)
		report(ctx->meta, task, file);
	return 0;
}

// Every mapping: a process can mmap the device and close the fd.
SEC("iter/task_vma")
int task_vma(struct bpf_iter__task_vma *ctx)
{
	struct task_struct *task = ctx->task;
	struct vm_area_struct *vma = ctx->vma;
	if (!task || !vma)
		return 0;
	struct file *file = vma->vm_file;
	if (file)
		report(ctx->meta, task, file);
	return 0;
}

// The kernel needs a GPL-compatible string for BTF access and bpf_seq_write;
// the MIT half keeps the source usable in this Apache-2.0 project.
char LICENSE[] SEC("license") = "Dual MIT/GPL";
