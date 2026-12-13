package e2e_test

import (
	"fmt"
	"math/rand/v2"
	"os"
	"slices"
	"strconv"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// target is the GPU the suite cordons and resets; neighbour is one it must not disturb.
func target(gpus []string) string { return gpus[len(gpus)-1] }

func neighbour(t *testing.T, gpus []string) string {
	t.Helper()
	if len(gpus) < 2 {
		t.Skip("needs a second GPU")
	}
	return gpus[0]
}

func TestCordonRefusesNewOpensOfThatGPUOnly(t *testing.T) {
	r, gpus := newRig(t)
	gpu, other := target(gpus), neighbour(t, gpus)

	gpuzap(t, r, "cordon", gpu)
	require.Equal(t, "Ready,Cordoned", status(t, r, gpu))
	require.ErrorIs(t, r.open(t, gpu), syscall.EBUSY)
	require.NoError(t, r.open(t, other))

	gpuzap(t, r, "uncordon", gpu)
	require.NoError(t, r.open(t, gpu))
}

func TestDrainRefusesAWorkloadAndLeavesItRunning(t *testing.T) {
	r, gpus := newRig(t)
	gpu := target(gpus)
	w := r.hold(t, gpu)

	out, err := run(t, r, "drain", gpu)
	require.Error(t, err)
	require.Contains(t, out, fmt.Sprintf("cannot drain: %s held by pid %d", gpu, w.pid))
	require.Equal(t, "Ready,Cordoned", status(t, r, gpu), "a refused drain keeps its cordon")
	pids, _ := holders(t, r, gpu)
	require.Contains(t, pids, w.pid, "the workload still holds the GPU")

	w.release()
	gpuzap(t, r, "uncordon", gpu)
}

func TestResetRefusesAWorkloadAndUndoesItsCordon(t *testing.T) {
	r, gpus := newRig(t)
	gpu := target(gpus)
	w := r.hold(t, gpu)

	out, err := run(t, r, "reset", gpu)
	require.Error(t, err)
	require.Contains(t, out, "cannot drain")
	require.Equal(t, "Ready", status(t, r, gpu))
	pids, _ := holders(t, r, gpu)
	require.Contains(t, pids, w.pid)
	w.release()
}

// TestResetLeavesTheOtherGPUsAlone is gpuzap's reason to exist: reset one GPU
// while a workload keeps running on another.
func TestResetLeavesTheOtherGPUsAlone(t *testing.T) {
	r, gpus := newRig(t)
	gpu, other := target(gpus), neighbour(t, gpus)
	w := r.hold(t, other)
	_, unitsBefore := holders(t, r, gpu)

	gpuzap(t, r, "reset", gpu)

	pids, _ := holders(t, r, other)
	require.Contains(t, pids, w.pid, "the workload on %s kept its GPU", other)
	require.Equal(t, "Ready", status(t, r, other))
	require.Equal(t, "Ready", status(t, r, gpu))
	_, unitsAfter := holders(t, r, gpu)
	require.ElementsMatch(t, unitsBefore, unitsAfter, "the units holding %s run again", gpu)
	w.release()
}

// TestResetRepeatedly resets one GPU GPUZAP_E2E_RESETS times and reports the
// success rate and timings, to GPUZAP_E2E_REPORT as Markdown when set.
func TestResetRepeatedly(t *testing.T) {
	r, gpus := newRig(t)
	gpu := target(gpus)
	n, err := strconv.Atoi(os.Getenv("GPUZAP_E2E_RESETS"))
	if err != nil {
		n = 5
	}
	var (
		took   []time.Duration
		failed []string
	)
	for i := range n {
		start := time.Now()
		out, err := run(t, r, "reset", gpu)
		took = append(took, time.Since(start))
		if err != nil {
			failed = append(failed, fmt.Sprintf("reset %d: %v: %s", i, err, out))
			gpuzap(t, r, "uncordon", gpu)
		}
	}
	slices.Sort(took)
	report := fmt.Sprintf("| %s resets | succeeded | p50 | p90 | max |\n|---|---|---|---|---|\n| %d | %d (%.1f%%) | %s | %s | %s |\n",
		gpu, n, n-len(failed), 100*float64(n-len(failed))/float64(n),
		took[n/2].Round(time.Millisecond), took[n*9/10].Round(time.Millisecond), took[n-1].Round(time.Millisecond))
	t.Log("\n" + report)
	if path := os.Getenv("GPUZAP_E2E_REPORT"); path != "" {
		require.NoError(t, os.WriteFile(path, []byte(report), 0o644))
	}
	require.Empty(t, failed, "every reset succeeds")
}

// TestResetInterrupted sends SIGINT at a random point of a reset: whatever
// it hit, the GPU ends ready and uncordoned and the stopped units run again.
func TestResetInterrupted(t *testing.T) {
	r, gpus := newRig(t)
	gpu := target(gpus)
	_, unitsBefore := holders(t, r, gpu)
	start := time.Now()
	gpuzap(t, r, "reset", gpu)
	took := time.Since(start)
	for range 10 {
		interrupt(t, r, time.Duration(rand.Int64N(int64(took))), "reset", gpu)
		require.Equal(t, "Ready", status(t, r, gpu))
		_, unitsAfter := holders(t, r, gpu)
		require.ElementsMatch(t, unitsBefore, unitsAfter, "the units holding %s run again", gpu)
	}
}
