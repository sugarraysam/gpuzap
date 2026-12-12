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
)

type Tool struct {
	// Path is nvidia-smi's path; empty looks it up in PATH.
	Path string
}

// Reset resets the GPU with the given UUID or PCI address. The driver refuses
// while any process other than nvidia-persistenced holds it.
func (t Tool) Reset(ctx context.Context, id string) error {
	_, err := t.run(ctx, "--gpu-reset", "-i", id)
	return err
}

// Health asks the driver for the GPU's UUID: nil when it answers with want.
func (t Tool) Health(ctx context.Context, id, want string) error {
	out, err := t.run(ctx, "--query-gpu=uuid", "--format=csv,noheader", "-i", id)
	if err != nil {
		return err
	}
	if got := strings.TrimSpace(out); got != want {
		return fmt.Errorf("nvidia-smi -i %s answered %q, want %q", id, got, want)
	}
	return nil
}

func (t Tool) run(ctx context.Context, args ...string) (string, error) {
	var out bytes.Buffer
	cmd := exec.CommandContext(ctx, cmp.Or(t.Path, "nvidia-smi"), args...) //nolint:gosec // fixed binary, args built here
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("nvidia-smi %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(out.String()))
	}
	return out.String(), nil
}
