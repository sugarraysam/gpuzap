// Package modules unloads kernel modules and loads them again with the
// parameters they had. It records each module it unloads under Dir and loads
// only those, so it never loads a module someone else removed.
package modules

import (
	"bufio"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/google/renameio/v2"
)

// DefaultDir is on tmpfs: a reboot loads every module anyway.
const DefaultDir = "/run/gpuzap/modules"

const sysModule = "/sys/module"

// ErrInUse is the error UnloadModule returns while something uses the module.
var ErrInUse = errors.New("in use")

type Unloader struct {
	// Dir holds one file per module gpuzap unloaded, with its parameters;
	// empty means DefaultDir.
	Dir string
	// SysModule is /sys/module; empty means the host's.
	SysModule string
	// Unload and Load override the syscall and modprobe, for tests.
	Unload func(name string) error
	Load   func(ctx context.Context, name string, params []string) error
}

func (m Unloader) record(name string) string { return filepath.Join(cmp.Or(m.Dir, DefaultDir), name) }

func (m Unloader) sys(name string, elem ...string) string {
	return filepath.Join(append([]string{cmp.Or(m.SysModule, sysModule), name}, elem...)...)
}

func (m Unloader) UnloadModule(_ context.Context, name string) error {
	if _, err := os.Stat(m.sys(name)); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err := m.idle(name); err != nil {
		return err
	}
	params, err := m.params(name)
	if err != nil {
		return err
	}
	// Recorded before the unload, so a gpuzap killed mid-unload still loads it again.
	if err := os.MkdirAll(cmp.Or(m.Dir, DefaultDir), 0o750); err != nil {
		return err
	}
	if err := renameio.WriteFile(m.record(name), []byte(strings.Join(params, "\n")), 0o600); err != nil {
		return err
	}
	unload := m.Unload
	if unload == nil {
		unload = deleteModule
	}
	if err := unload(name); err != nil {
		return errors.Join(fmt.Errorf("unload %s: %w", name, err), os.Remove(m.record(name)))
	}
	return nil
}

// idle checks what the kernel would: no other module depends on it, and its
// reference count, which every open file of its devices raises, is zero.
func (m Unloader) idle(name string) error {
	refcnt, err := os.ReadFile(m.sys(name, "refcnt"))
	if err != nil {
		return err
	}
	n, err := strconv.Atoi(strings.TrimSpace(string(refcnt)))
	if err != nil {
		return fmt.Errorf("%s refcnt: %w", name, err)
	}
	holders, err := os.ReadDir(m.sys(name, "holders"))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	var users []string
	for _, h := range holders {
		users = append(users, h.Name())
	}
	switch {
	case len(users) > 0:
		return fmt.Errorf("unload %s: %w by %s", name, ErrInUse, strings.Join(users, ", "))
	case n > 0:
		return fmt.Errorf("unload %s: %w: %d references, such as open device files", name, ErrInUse, n)
	}
	return nil
}

// params reads the module's readable parameters as name=value.
func (m Unloader) params(name string) ([]string, error) {
	entries, err := os.ReadDir(m.sys(name, "parameters"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range entries {
		v, err := os.ReadFile(m.sys(name, "parameters", e.Name()))
		if errors.Is(err, fs.ErrPermission) {
			continue
		}
		if err != nil {
			return nil, err
		}
		out = append(out, e.Name()+"="+strings.TrimSpace(string(v)))
	}
	return out, nil
}

func (m Unloader) LoadModule(ctx context.Context, name string) error {
	f, err := os.Open(m.record(name))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var params []string
	scan := bufio.NewScanner(f)
	for scan.Scan() {
		if line := strings.TrimSpace(scan.Text()); line != "" {
			params = append(params, line)
		}
	}
	if err := errors.Join(scan.Err(), f.Close()); err != nil {
		return err
	}
	if _, err := os.Stat(m.sys(name)); errors.Is(err, fs.ErrNotExist) {
		load := m.Load
		if load == nil {
			load = modprobe
		}
		if err := load(ctx, name, params); err != nil {
			return fmt.Errorf("load %s: %w", name, err)
		}
	}
	return os.Remove(m.record(name))
}

func modprobe(ctx context.Context, name string, params []string) error {
	out, err := exec.CommandContext(ctx, "modprobe", append([]string{name}, params...)...).CombinedOutput() //nolint:gosec // a module gpuzap unloaded, its own parameters
	if err != nil {
		return fmt.Errorf("modprobe: %w: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}
