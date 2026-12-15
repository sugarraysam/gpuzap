//go:build e2e

// Package kubernetes checks gpuzap on a Kubernetes node whose pods hold GPUs.
package kubernetes

import (
	"testing"

	"github.com/sugarraysam/gpuzap/e2e/internal/lib/profile"
)

func TestMain(m *testing.M) { profile.Main(m) }
