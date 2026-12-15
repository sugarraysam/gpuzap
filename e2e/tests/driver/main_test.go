//go:build e2e

// Package driver checks what gpuzap finds through the vendor driver alone: the GPUs, or no driver at all.
package driver

import (
	"testing"

	"github.com/sugarraysam/gpuzap/e2e/internal/lib/profile"
)

func TestMain(m *testing.M) { profile.Main(m) }
