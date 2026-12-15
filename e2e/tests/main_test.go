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

	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"
)

// Profile is e2e/profiles/<name>.yml, as prepare.yml records it.
type Profile struct {
	Name   string   `json:"name"`
	Vendor string   `json:"vendor"`
	Model  string   `json:"model"`
	GPUs   int      `json:"gpus"`
	Roles  []string `json:"roles"`
	// Runtime is the container runtime of a Kubernetes profile: containerd or crio.
	Runtime string `json:"runtime"`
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
	var uts unix.Utsname
	_ = unix.Uname(&uts)
	fmt.Printf("profile %s, model %q, on Linux %s\n", profile.Name, profile.Model, unix.ByteSliceToString(uts.Release[:]))
	os.Exit(m.Run())
}

// gpuzap runs the installed CLI and returns its combined output.
func gpuzap(t *testing.T, args ...string) (string, error) {
	t.Helper()
	out, err := exec.Command("gpuzap", args...).CombinedOutput()
	t.Logf("gpuzap %s\n%s", strings.Join(args, " "), out)
	return string(out), err
}

func mustGpuzap(t *testing.T, args ...string) string {
	t.Helper()
	out, err := gpuzap(t, args...)
	require.NoError(t, err, out)
	return out
}

// rows parses a table gpuzap printed, cutting each line at the columns of its
// header, since a cell such as NotReady(...) may hold spaces.
func rows(t *testing.T, out string) []map[string]string {
	t.Helper()
	lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
	require.NotEmpty(t, lines)
	header := lines[0]
	var starts []int
	var names []string
	for i := 0; i < len(header); {
		if header[i] == ' ' {
			i++
			continue
		}
		end := strings.Index(header[i:], "   ")
		if end < 0 {
			end = len(header) - i
		}
		starts = append(starts, i)
		names = append(names, header[i:i+end])
		i += end
	}
	var table []map[string]string
	for _, line := range lines[1:] {
		row := map[string]string{}
		for c, start := range starts {
			end := len(line)
			if c+1 < len(starts) && starts[c+1] < len(line) {
				end = starts[c+1]
			}
			if start < len(line) {
				row[names[c]] = strings.TrimSpace(line[start:end])
			}
		}
		table = append(table, row)
	}
	return table
}
