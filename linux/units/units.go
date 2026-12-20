// Package units stops and starts systemd units over D-Bus. It records each
// unit it stops in gpuzap's state file and starts only those, so it never
// starts a unit someone else stopped.
package units

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/coreos/go-systemd/v22/dbus"
	godbus "github.com/godbus/dbus/v5"

	"github.com/sugarraysam/gpuzap/internal/schema"
	"github.com/sugarraysam/gpuzap/internal/state"
)

type Manager struct {
	// StateFile records the units gpuzap stopped; empty means
	// /run/gpuzap/state.json.
	StateFile string
}

func (m Manager) state() state.File { return state.File{Path: m.StateFile} }

func isUnit(name string) func(schema.Unit) bool {
	return func(u schema.Unit) bool { return u.Name == name }
}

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
	if active, _ := prop.Value.Value().(string); active != "active" && active != "activating" && active != "reloading" {
		return nil
	}
	// Recorded before the stop, so a gpuzap killed mid-stop still starts it again.
	err = m.state().Update(func(s *schema.State) error {
		if !slices.ContainsFunc(s.Units, isUnit(name)) {
			s.Units = append(s.Units, schema.Unit{Name: name})
		}
		return nil
	})
	if err != nil {
		return err
	}
	return run(ctx, conn, name, (*dbus.Conn).StopUnitContext)
}

func (m Manager) StartUnit(ctx context.Context, name string) error {
	s, err := m.state().Read()
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(s.Units, isUnit(name)) {
		return nil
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
	return m.state().Update(func(s *schema.State) error {
		s.Units = slices.DeleteFunc(s.Units, isUnit(name))
		return nil
	})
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
