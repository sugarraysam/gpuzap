//go:build e2e

// Package host checks gpuzap on a GPU host running the vendor's daemons: cordon, drain, reset, uncordon, and the faults between them.
package host

import (
	"testing"

	"github.com/sugarraysam/gpuzap/e2e/internal/lib/profile"
)

func TestMain(m *testing.M) { profile.Main(m) }
