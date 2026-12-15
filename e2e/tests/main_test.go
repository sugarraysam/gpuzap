//go:build e2e

// Package tests checks gpuzap as root on a VM that a Molecule scenario built
// from a profile; see e2e/README.md. make e2e-build compiles it for Linux.
package tests

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
)

// Profile is e2e/profiles/<name>.yml, as prepare.yml records it.
type Profile struct {
	Name   string `json:"name"`
	Vendor string `json:"vendor"`
	GPUs   int    `json:"gpus"`
}

var profile Profile

func TestMain(m *testing.M) {
	data, err := os.ReadFile("/etc/gpuzap-e2e/profile.json")
	if err == nil {
		err = json.Unmarshal(data, &profile)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "read the profile:", err)
		os.Exit(2)
	}
	os.Exit(m.Run())
}

// gpuzap runs the installed CLI and returns its combined output.
func gpuzap(t *testing.T, args ...string) (string, error) {
	t.Helper()
	out, err := exec.CommandContext(t.Context(), "gpuzap", args...).CombinedOutput()
	t.Logf("gpuzap %s\n%s", strings.Join(args, " "), out)
	return string(out), err
}
