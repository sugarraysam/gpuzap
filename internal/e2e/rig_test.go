package e2e_test

import (
	"bufio"
	"bytes"
	"cmp"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

const holdEnv = "GPUZAP_E2E_HOLD"

var binary string

func TestMain(m *testing.M) {
	if path := os.Getenv(holdEnv); path != "" {
		os.Exit(hold(path))
	}
	os.Exit(build(m))
}

func build(m *testing.M) int {
	binary = os.Getenv("GPUZAP_E2E_BINARY")
	if binary == "" {
		dir, err := os.MkdirTemp("", "gpuzap-e2e")
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		defer os.RemoveAll(dir)
		binary = filepath.Join(dir, "gpuzap")
		cmd := exec.Command("go", "build", "-o", binary, "../../cmd/gpuzap")
		cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
		if out, err := cmd.CombinedOutput(); err != nil {
			fmt.Fprintf(os.Stderr, "build gpuzap: %v\n%s", err, out)
			return 1
		}
	}
	return m.Run()
}

// hold is a workload: it keeps path open until its stdin closes.
func hold(path string) int {
	f, err := os.Open(path)
	if err != nil {
		fmt.Println(err)
		return 1
	}
	defer f.Close()
	fmt.Println("ready")
	_, _ = io.Copy(io.Discard, os.Stdin)
	return 0
}

// A rig is a machine the suite drives gpuzap on: the emulator, or a real host.
type rig interface {
	env() []string
	// hold starts a workload, outside any unit or pod, that keeps gpu open.
	hold(t *testing.T, gpu string) workload
	// open opens gpu and closes it again, the way a new workload would.
	open(t *testing.T, gpu string) error
}

type workload struct {
	pid     int
	release func()
}

// newRig picks the rig GPUZAP_E2E_VENDOR names and checks that every GPU
// starts ready and uncordoned.
func newRig(t *testing.T) (rig, []string) {
	t.Helper()
	var r rig
	switch vendor := cmp.Or(os.Getenv("GPUZAP_E2E_VENDOR"), "fakenvidia"); vendor {
	case "fakenvidia":
		r = newEmulator(t)
	case "nvidia":
		r = newHost(t, vendor)
	default:
		t.Fatalf("GPUZAP_E2E_VENDOR=%s: want fakenvidia or nvidia", vendor)
	}
	gpus := listGPUs(t, r)
	require.NotEmpty(t, gpus, "no GPU found")
	t.Cleanup(func() {
		if t.Failed() {
			return
		}
		for _, row := range table(t, r, "get", "gpus") {
			require.Equal(t, "Ready", row[1], "%s ends ready and uncordoned", row[0])
		}
	})
	return r, gpus
}

func listGPUs(t *testing.T, r rig) []string {
	t.Helper()
	var gpus []string
	for _, row := range table(t, r, "get", "gpus") {
		require.Equal(t, "Ready", row[1], "%s must start ready and uncordoned", row[0])
		gpus = append(gpus, row[0])
	}
	return gpus
}

func run(t *testing.T, r rig, args ...string) (string, error) {
	t.Helper()
	cmd := exec.Command(binary, args...)
	cmd.Env = append(os.Environ(), r.env()...)
	out, err := cmd.CombinedOutput()
	t.Logf("$ gpuzap %s\n%s", strings.Join(args, " "), out)
	return string(out), err
}

func gpuzap(t *testing.T, r rig, args ...string) string {
	t.Helper()
	out, err := run(t, r, args...)
	require.NoError(t, err, out)
	return out
}

// table runs a get command and returns its rows, header dropped.
func table(t *testing.T, r rig, args ...string) [][]string {
	t.Helper()
	var rows [][]string
	for i, line := range strings.Split(strings.TrimSpace(gpuzap(t, r, args...)), "\n") {
		if i > 0 {
			rows = append(rows, strings.Fields(line))
		}
	}
	return rows
}

func status(t *testing.T, r rig, gpu string) string {
	t.Helper()
	for _, row := range table(t, r, "get", "gpus") {
		if row[0] == gpu {
			return row[1]
		}
	}
	t.Fatalf("no %s", gpu)
	return ""
}

// holders returns the pids holding gpu and the units they run in.
func holders(t *testing.T, r rig, gpu string) (pids []int, units []string) {
	t.Helper()
	for _, row := range table(t, r, "get", "holders", gpu) {
		pid, err := strconv.Atoi(row[1])
		require.NoError(t, err)
		pids = append(pids, pid)
		if row[3] != "-" && !slices.Contains(units, row[3]) {
			units = append(units, row[3])
		}
	}
	return pids, units
}

type emulator struct{ state string }

func newEmulator(t *testing.T) emulator {
	t.Helper()
	e := emulator{state: filepath.Join(t.TempDir(), "emulator.json")}
	gpuzap(t, e, "emulator", "init", "--gpus", "8")
	return e
}

func (e emulator) env() []string {
	return []string{"GPUZAP_VENDOR=fakenvidia", "GPUZAP_EMULATOR_STATE=" + e.state}
}

var heldPID = regexp.MustCompile(`pid (\d+) holds`)

func (e emulator) hold(t *testing.T, gpu string) workload {
	t.Helper()
	out := gpuzap(t, e, "emulator", "hold", gpu, "--container", strings.Repeat("e2e", 20), "--command", "python")
	m := heldPID.FindStringSubmatch(out)
	require.Len(t, m, 2, out)
	pid, err := strconv.Atoi(m[1])
	require.NoError(t, err)
	return workload{pid: pid, release: func() { gpuzap(t, e, "emulator", "release", m[1]) }}
}

func (e emulator) open(t *testing.T, gpu string) error {
	t.Helper()
	out, err := run(t, e, "emulator", "hold", gpu)
	if err != nil {
		return fmt.Errorf("%s: %w", strings.TrimSpace(out), syscall.EBUSY)
	}
	m := heldPID.FindStringSubmatch(out)
	require.Len(t, m, 2, out)
	gpuzap(t, e, "emulator", "release", m[1])
	return nil
}

// host is this machine, with real GPUs that the suite resets.
type host struct{ vendor string }

func newHost(t *testing.T, vendor string) host {
	t.Helper()
	require.Zero(t, os.Geteuid(), "GPUZAP_E2E_VENDOR=%s needs root: it cordons and resets this machine's GPUs", vendor)
	h := host{vendor: vendor}
	t.Cleanup(func() { _, _ = run(t, h, "uncordon", "all") })
	return h
}

func (h host) env() []string { return []string{"GPUZAP_VENDOR=" + h.vendor} }

func devicePath(gpu string) string {
	return "/dev/nvidia" + strings.TrimPrefix(gpu, "gpu")
}

func (h host) hold(t *testing.T, gpu string) workload {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^$")
	cmd.Env = append(os.Environ(), holdEnv+"="+devicePath(gpu))
	stdin, err := cmd.StdinPipe()
	require.NoError(t, err)
	stdout, err := cmd.StdoutPipe()
	require.NoError(t, err)
	require.NoError(t, cmd.Start())
	line, err := bufio.NewReader(stdout).ReadString('\n')
	require.NoError(t, err)
	require.Equal(t, "ready\n", line, "the workload opens %s", devicePath(gpu))
	released := false
	release := func() {
		if !released {
			released = true
			_ = stdin.Close()
			_ = cmd.Wait()
		}
	}
	t.Cleanup(release)
	return workload{pid: cmd.Process.Pid, release: release}
}

func (h host) open(_ *testing.T, gpu string) error {
	f, err := os.Open(devicePath(gpu))
	if err != nil {
		return err
	}
	return f.Close()
}

// interrupt starts gpuzap, sends it SIGINT after delay and waits for it to exit.
func interrupt(t *testing.T, r rig, delay time.Duration, args ...string) {
	t.Helper()
	var out bytes.Buffer
	cmd := exec.Command(binary, args...)
	cmd.Env = append(os.Environ(), r.env()...)
	cmd.Stdout, cmd.Stderr = &out, &out
	require.NoError(t, cmd.Start())
	time.Sleep(delay)
	_ = cmd.Process.Signal(os.Interrupt)
	err := cmd.Wait()
	t.Logf("$ gpuzap %s (SIGINT after %s): %v\n%s", strings.Join(args, " "), delay, err, out.String())
}
