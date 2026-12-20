// Package smi runs nvidia-smi to reset a GPU, to ask the driver whether a
// GPU answers, and to have nvidia-persistenced keep it open (ASSUMPTIONS.md
// N4, N6, N16).
package smi

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"strings"

	"github.com/sugarraysam/gpuzap/gpu"
)

type Tool struct {
	// Path is nvidia-smi's path; empty looks it up in PATH.
	Path string
	// Proc is procfs, where Persist looks for nvidia-persistenced; nil is /proc.
	Proc fs.FS
}

// Reset resets the GPU. The driver refuses while any process other than
// nvidia-persistenced holds it. Cancelling ctx does not stop a reset.
func (t Tool) Reset(ctx context.Context, info gpu.DeviceInfo) error {
	// Killed midway, the reset leaves the GPU in the driver's drain state (ASSUMPTIONS.md N21).
	_, err := t.run(context.WithoutCancel(ctx), "--gpu-reset", "-i", id(info))
	return err
}

// Persist asks nvidia-persistenced to keep the GPU open: with the daemon
// running, nvidia-smi sets persistence mode through it (ASSUMPTIONS.md N16).
// Without the daemon it returns errors.ErrUnsupported and changes nothing.
func (t Tool) Persist(ctx context.Context, info gpu.DeviceInfo) error {
	running, err := t.persistenced()
	if err != nil {
		return err
	}
	if !running {
		return fmt.Errorf("nvidia-persistenced is not running: %w", errors.ErrUnsupported)
	}
	_, err = t.run(ctx, "--persistence-mode=1", "-i", id(info))
	return err
}

// persistenced looks for the daemon by its command, truncated to 15 bytes by
// the kernel, so a daemon in the driver's container counts too.
func (t Tool) persistenced() (bool, error) {
	proc := t.Proc
	if proc == nil {
		proc = os.DirFS("/proc")
	}
	entries, err := fs.ReadDir(proc, ".")
	if err != nil {
		return false, err
	}
	for _, e := range entries {
		comm, err := fs.ReadFile(proc, e.Name()+"/comm")
		if err == nil && strings.TrimSpace(string(comm)) == "nvidia-persiste" {
			return true, nil
		}
	}
	return false, nil
}

// Health asks the driver for the GPU's UUID: nil when it answers with the one
// info has, or with any UUID when info has none yet.
func (t Tool) Health(ctx context.Context, info gpu.DeviceInfo) error {
	out, err := t.run(ctx, "--query-gpu=uuid", "--format=csv,noheader", "-i", id(info))
	if err != nil {
		return err
	}
	got := strings.TrimSpace(out)
	switch {
	case info.UUID != "" && got != info.UUID:
		return fmt.Errorf("nvidia-smi -i %s answered %q, want %q", id(info), got, info.UUID)
	case info.UUID == "" && !strings.HasPrefix(got, "GPU-"):
		return fmt.Errorf("nvidia-smi -i %s answered %q, want a GPU UUID", id(info), got)
	}
	return nil
}

func id(info gpu.DeviceInfo) string { return cmp.Or(info.UUID, info.PCIAddress) }

func (t Tool) run(ctx context.Context, args ...string) (string, error) {
	var out bytes.Buffer
	cmd := exec.CommandContext(ctx, cmp.Or(t.Path, "nvidia-smi"), args...) //nolint:gosec // fixed binary, args built here
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("nvidia-smi %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(out.String()))
	}
	return out.String(), nil
}
