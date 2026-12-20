//go:build e2e

// Package gpuzap runs the installed gpuzap, the program under test, and reads
// what it prints and leaves behind.
package gpuzap

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/sugarraysam/gpuzap/internal/schema"
)

// Run runs gpuzap with args and returns its combined output.
func Run(t *testing.T, args ...string) (string, error) {
	t.Helper()
	out, err := exec.Command("gpuzap", args...).CombinedOutput()
	t.Logf("gpuzap %s\n%s", strings.Join(args, " "), out)
	return string(out), err
}

// Started is a gpuzap that Start left running.
type Started struct {
	cmd  *exec.Cmd
	out  strings.Builder
	args []string
}

// Start starts gpuzap with args in a process group of its own, so a test can
// signal the group as a terminal or systemd would.
func Start(t *testing.T, args ...string) *Started {
	t.Helper()
	s := &Started{cmd: exec.Command("gpuzap", args...), args: args}
	s.cmd.Stdout, s.cmd.Stderr = &s.out, &s.out
	s.cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	require.NoError(t, s.cmd.Start())
	t.Cleanup(func() {
		if s.cmd.ProcessState == nil {
			_ = s.cmd.Process.Kill()
			_ = s.cmd.Wait()
		}
	})
	return s
}

// Signal sends sig to gpuzap alone, or to its whole process group.
func (s *Started) Signal(t *testing.T, sig syscall.Signal, group bool) {
	t.Helper()
	pid := s.cmd.Process.Pid
	if group {
		pid = -pid
	}
	require.NoError(t, syscall.Kill(pid, sig))
}

// Wait waits for gpuzap to exit and returns what Run would.
func (s *Started) Wait(t *testing.T) (string, error) {
	t.Helper()
	err := s.cmd.Wait()
	t.Logf("gpuzap %s\n%s", strings.Join(s.args, " "), s.out.String())
	return s.out.String(), err
}

// ExitCode is the status a Run that returned err exited with.
func ExitCode(t *testing.T, err error) int {
	t.Helper()
	if err == nil {
		return 0
	}
	exit, ok := errors.AsType[*exec.ExitError](err)
	require.True(t, ok, "gpuzap did not run: %v", err)
	return exit.ExitCode()
}

// MustRun is Run for a run that has to succeed.
func MustRun(t *testing.T, args ...string) string {
	t.Helper()
	out, err := Run(t, args...)
	require.NoError(t, err, out)
	return out
}

// JSON runs gpuzap with args and --json, and decodes what it prints on stdout into v.
func JSON(t *testing.T, v any, args ...string) {
	t.Helper()
	cmd := exec.Command("gpuzap", append(args, "--json")...)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	t.Logf("gpuzap %s --json\n%s%s", strings.Join(args, " "), out, stderr.String())
	require.NoError(t, err, stderr.String())
	require.NoError(t, json.Unmarshal(out, v), string(out))
}

// Rows parses a table gpuzap printed, cutting each line at the columns of its
// header, since a cell such as NotReady(...) may hold spaces.
func Rows(t *testing.T, out string) []map[string]string {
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

// Status is gpu's STATUS in `gpuzap get gpus`.
func Status(t *testing.T, gpu string) string {
	t.Helper()
	for _, row := range Rows(t, MustRun(t, "get", "gpus")) {
		if row["NAME"] == gpu {
			return row["STATUS"]
		}
	}
	require.FailNow(t, "no such GPU", gpu)
	return ""
}

// Holders maps each unit holding gpu to what a drain would do with it.
func Holders(t *testing.T, gpu string) map[string]string {
	t.Helper()
	got := map[string]string{}
	for _, row := range Rows(t, MustRun(t, "get", "holders", gpu)) {
		got[row["UNIT"]] = row["ON DRAIN"]
	}
	return got
}

// ExemptCgroups are the cgroups gpuzap moves into to open cordoned GPUs during a reset.
func ExemptCgroups(t *testing.T) []string {
	t.Helper()
	dirs, err := filepath.Glob("/sys/fs/cgroup/gpuzap-exempt-*")
	require.NoError(t, err)
	return dirs
}

// StateFile is where gpuzap records what a drain stopped.
const StateFile = "/run/gpuzap/state.json"

// State reads StateFile, checked against its schema; empty when there is none.
func State(t *testing.T) schema.State {
	t.Helper()
	var s schema.State
	data, err := os.ReadFile(StateFile)
	if errors.Is(err, fs.ErrNotExist) {
		return s
	}
	require.NoError(t, err)
	require.NoError(t, schema.Validate("state.schema.json", data), string(data))
	require.NoError(t, json.Unmarshal(data, &s))
	return s
}
