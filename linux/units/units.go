// Package units stops and starts systemd units over D-Bus.
package units

import (
	"context"
	"fmt"
	"strings"

	"github.com/coreos/go-systemd/v22/dbus"
)

type Manager struct{}

func (Manager) StopUnit(ctx context.Context, name string) error {
	return run(ctx, name, (*dbus.Conn).StopUnitContext)
}

func (Manager) StartUnit(ctx context.Context, name string) error {
	conn, err := dbus.NewSystemConnectionContext(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	props, err := conn.GetUnitPropertiesContext(ctx, name)
	if err != nil {
		return err
	}
	fileState, _ := props["UnitFileState"].(string)
	if props["LoadState"] != "loaded" || !strings.HasPrefix(fileState, "enabled") {
		return nil
	}
	return run(ctx, name, (*dbus.Conn).StartUnitContext)
}

type job func(c *dbus.Conn, ctx context.Context, name, mode string, ch chan<- string) (int, error)

func run(ctx context.Context, name string, j job) error {
	conn, err := dbus.NewSystemConnectionContext(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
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
