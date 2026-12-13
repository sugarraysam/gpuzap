// Package smi runs nvidia-smi to reset a GPU and to ask the driver whether a
// GPU answers (ASSUMPTIONS.md N4, N6).
package smi

import (
	"bytes"
	"cmp"
	"context"
	"fmt"
	"os/exec"
	"strings"

	"github.com/sugarraysam/gpuzap/gpu"
)

type Tool struct {
	// Path is nvidia-smi's path; empty looks it up in PATH.
	Path string
}

// Reset resets the GPU. The driver refuses while any process other than
// nvidia-persistenced holds it.
func (t Tool) Reset(ctx context.Context, info gpu.DeviceInfo) error {
	_, err := t.run(ctx, "--gpu-reset", "-i", id(info))
	return err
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
