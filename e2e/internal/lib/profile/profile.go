//go:build e2e

// Package profile is the profile a Molecule scenario built the VM from, as
// prepare.yml records it.
package profile

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"testing"

	"golang.org/x/sys/unix"
)

// Profile is e2e/profiles/<name>.yml with the scenario's model merged in.
type Profile struct {
	Name   string   `json:"name"`
	Vendor string   `json:"vendor"`
	Model  string   `json:"model"`
	GPUs   int      `json:"gpus"`
	Roles  []string `json:"roles"`
	// Driver is the version the fake driver reports; empty for its default.
	Driver string `json:"driver"`
	// NvidiaDRM loads a fake nvidia_drm with modeset=1.
	NvidiaDRM bool `json:"nvidia_drm"`
	// Runtime is the container runtime of a Kubernetes profile: containerd,
	// containerd-k3s or crio.
	Runtime string `json:"runtime"`
}

const path = "/etc/gpuzap-e2e/profile.json"

var current Profile

// Main is every test package's TestMain: it loads the profile, then runs the tests.
func Main(m *testing.M) {
	data, err := os.ReadFile(path)
	if err == nil {
		err = json.Unmarshal(data, &current)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "read the profile:", err)
		os.Exit(2)
	}
	var uts unix.Utsname
	_ = unix.Uname(&uts)
	fmt.Printf("profile %s, model %q, on Linux %s\n", current.Name, current.Model, unix.ByteSliceToString(uts.Release[:]))
	os.Exit(m.Run())
}

// Get returns the profile Main loaded.
func Get() Profile { return current }

// Has reports whether the profile applies role.
func (p Profile) Has(role string) bool { return slices.Contains(p.Roles, role) }

// GPUNames are the names gpuzap gives the profile's GPUs: gpu0, gpu1, …
func (p Profile) GPUNames() []string {
	names := make([]string, p.GPUs)
	for i := range names {
		names[i] = fmt.Sprintf("gpu%d", i)
	}
	return names
}
