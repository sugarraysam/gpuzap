// Package units stops and starts systemd units over D-Bus. It records each
// unit it stops under Dir and starts only those, so it never starts a unit
// someone else stopped.
package units

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/coreos/go-systemd/v22/dbus"
	godbus "github.com/godbus/dbus/v5"
)

// DefaultDir is on tmpfs, so a reboot, which starts every unit anyway,
// forgets what gpuzap stopped.
const DefaultDir = "/run/gpuzap/stopped"

type Manager struct {
	// Dir holds one file per unit gpuzap stopped; empty means DefaultDir.
	Dir string
}

func (m Manager) record(name string) string { return filepath.Join(cmp.Or(m.Dir, DefaultDir), name) }

func (m Manager) StopUnit(ctx context.Context, name string) error {
	conn, err := dbus.NewSystemConnectionContext(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	prop, err := conn.GetUnitPropertyContext(ctx, name, "ActiveState")
	if err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	if state, _ := prop.Value.Value().(string); state != "active" && state != "activating" && state != "reloading" {
		return nil
	}
	// Recorded before the stop, so a gpuzap killed mid-stop still starts it again.
	if err := os.MkdirAll(cmp.Or(m.Dir, DefaultDir), 0o750); err != nil {
		return err
	}
	if err := os.WriteFile(m.record(name), nil, 0o600); err != nil {
		return err
	}
	return run(ctx, conn, name, (*dbus.Conn).StopUnitContext)
}

func (m Manager) StartUnit(ctx context.Context, name string) error {
	if _, err := os.Stat(m.record(name)); errors.Is(err, fs.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	conn, err := dbus.NewSystemConnectionContext(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	// systemd refuses to start a unit that hit its start limit until its failed
	// state is cleared; a unit it unloaded once stopped has none.
	if err := conn.ResetFailedUnitContext(ctx, name); err != nil && !notLoaded(err) {
		return fmt.Errorf("reset-failed %s: %w", name, err)
	}
	if err := run(ctx, conn, name, (*dbus.Conn).StartUnitContext); err != nil {
		return err
	}
	return os.Remove(m.record(name))
}

func notLoaded(err error) bool {
	var e godbus.Error
	return errors.As(err, &e) && e.Name == "org.freedesktop.systemd1.NoSuchUnit"
}

type job func(c *dbus.Conn, ctx context.Context, name, mode string, ch chan<- string) (int, error)

func run(ctx context.Context, conn *dbus.Conn, name string, j job) error {
	done := make(chan string, 1)
	if _, err := j(conn, ctx, name, "replace", done); err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	select {
	case result := <-done:
		if result != "done" {
			return fmt.Errorf("%s: job %s", name, result)
		}
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
