package drain_test

import (
	"bytes"
	"cmp"
	"context"
	"fmt"
	"maps"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/labels"

	"github.com/sugarraysam/gpuzap/drain"
	"github.com/sugarraysam/gpuzap/gpu"
	"github.com/sugarraysam/gpuzap/vendors/fakenvidia"
)

// TestResetChaos resets random GPUs of random machines, under random holders,
// faults and interrupts, and checks the invariants every reset must keep.
// GPUZAP_CHAOS_RUNS sets how many runs; GPUZAP_CHAOS_SEED replays a failure.
func TestResetChaos(t *testing.T) {
	runs, err := strconv.Atoi(cmp.Or(os.Getenv("GPUZAP_CHAOS_RUNS"), "100"))
	require.NoError(t, err)
	seed, err := strconv.ParseUint(cmp.Or(os.Getenv("GPUZAP_CHAOS_SEED"), strconv.FormatInt(time.Now().UnixNano(), 10)), 10, 64)
	require.NoError(t, err)
	for i := range runs {
		t.Run(strconv.Itoa(i), func(t *testing.T) {
			t.Parallel()
			s := newScenario(rand.New(rand.NewPCG(seed, uint64(i))))
			t.Logf("replay: GPUZAP_CHAOS_SEED=%d go test ./drain -run 'TestResetChaos/%d$'\n%s", seed, i, s)
			s.run(t)
		})
	}
}

type holderKind string

const (
	workload holderKind = "workload" // a process in a plain container: blocks
	agent    holderKind = "agent"    // a process in a unit gpuzap does not manage: blocks
	trainPod holderKind = "pod"      // a pod container: evicted, restarts in place
	keptPod  holderKind = "kept-pod" // a pod --keep-pods names: kept, so the reset fails
	daemon   holderKind = "daemon"   // a pod running a vendor daemon, such as the driver container: kept
)

type holding struct {
	kind holderKind
	gpus []int
}

type scenario struct {
	gpus      int
	oneGroup  bool
	holders   []holding
	cordoned  []int
	faults    map[int]fakenvidia.Fault
	targets   []int
	interrupt int64
	dryRun    bool
}

func newScenario(rng *rand.Rand) scenario {
	s := scenario{gpus: 1 + rng.IntN(8), oneGroup: rng.IntN(5) == 0, faults: map[int]fakenvidia.Fault{}}
	some := func(most int) []int {
		return rng.Perm(s.gpus)[:1+rng.IntN(min(most, s.gpus))]
	}
	kinds := []holderKind{workload, agent, trainPod, trainPod, keptPod, daemon}
	for range rng.IntN(4) {
		s.holders = append(s.holders, holding{kind: kinds[rng.IntN(len(kinds))], gpus: some(2)})
	}
	for i := range s.gpus {
		if rng.IntN(7) == 0 {
			s.cordoned = append(s.cordoned, i)
		}
		switch rng.IntN(12) {
		case 0:
			s.faults[i] = fakenvidia.Fault{Unhealthy: true}
		case 1:
			s.faults[i] = fakenvidia.Fault{Broken: true}
		case 2:
			s.faults[i] = fakenvidia.Fault{FailReset: true}
		}
	}
	s.targets = some(3)
	if rng.IntN(4) == 0 {
		s.interrupt = 1 + rng.Int64N(25)
	}
	s.dryRun = rng.IntN(10) == 0
	return s
}

func (s scenario) String() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%d GPUs, one reset group %v, reset %v, dry run %v, interrupt at call %d\n",
		s.gpus, s.oneGroup, s.targets, s.dryRun, s.interrupt)
	for _, h := range s.holders {
		fmt.Fprintf(&b, "  %s holds %v\n", h.kind, h.gpus)
	}
	fmt.Fprintf(&b, "  cordoned %v, faults %v", s.cordoned, s.faults)
	return b.String()
}

func (s scenario) run(t *testing.T) {
	t.Helper()
	ctx := t.Context()
	e := &emulator{t: t, host: fakenvidia.New(filepath.Join(t.TempDir(), "state.json")), out: &bytes.Buffer{}}
	require.NoError(t, e.host.Init(fakenvidia.ModelH100, s.gpus))
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	host := &chaosHost{Host: e.host, oneGroup: s.oneGroup, cancelAt: s.interrupt, cancel: cancel}
	all, err := host.Devices(ctx)
	require.NoError(t, err)
	host.calls.Store(0)
	for n, h := range s.holders {
		var p fakenvidia.Process
		switch h.kind {
		case workload:
			p = fakenvidia.Process{Command: "python", Container: fmt.Sprintf("%064d", n)}
		case agent:
			p = fakenvidia.Process{Command: "agent", Unit: "gpu-agent.service"}
		case trainPod:
			p = fakenvidia.Process{Command: "python", Pod: pod("ml", "train-"+strconv.Itoa(n), "main")}
		case keptPod:
			p = fakenvidia.Process{Command: "python", Pod: pod("ml", "serve-"+strconv.Itoa(n), "main", "tier", "critical")}
		case daemon:
			p = fakenvidia.Process{Command: "nvidia-persistenced", Pod: pod("gpu", "driver-"+strconv.Itoa(n), "driver")}
		}
		_, err := e.host.Hold(p, pick(all, h.gpus))
		require.NoError(t, err)
	}
	for _, i := range s.cordoned {
		require.NoError(t, e.host.Cordon(ctx, all[i].Info().File, 0))
	}
	for i, f := range s.faults {
		require.NoError(t, e.host.Inject(all[i], f))
	}

	h := drain.Helper{
		Host: host, Out: e.out, Timeout: time.Second, PollInterval: time.Millisecond,
		Pods: drain.PodPolicy{Evict: labels.Everything(), Keep: labels.SelectorFromSet(labels.Set{"tier": "critical"})},
	}
	targets := pick(all, s.targets)
	group := all
	if !s.oneGroup {
		group = targets
	}
	before := snap(t, e, h, all)
	err = h.Reset(runCtx, targets, s.dryRun)
	after := snap(t, e, h, all)
	t.Logf("err: %v\n%s", err, e.out)

	lockCtx, unlockCancel := context.WithTimeout(ctx, time.Second)
	defer unlockCancel()
	unlock, lockErr := e.host.Lock(lockCtx)
	require.NoError(t, lockErr, "the run released the host lock")
	require.NoError(t, unlock())

	require.Empty(t, after.leased, "a run that returns leaves no leased cordon behind")
	require.True(t, after.dcgm, "dcgm runs again")
	for _, d := range all {
		name := d.Info().Name
		if after.resets[name] > before.resets[name] {
			require.NotContains(t, before.blockedOn, name, "never reset a GPU a workload holds")
		}
		if !slices.Contains(group, d) {
			require.Equal(t, before.cordoned[name], after.cordoned[name], "%s is outside the reset group", name)
			require.Equal(t, before.resets[name], after.resets[name], "%s is outside the reset group", name)
		}
	}
	for pid, p := range before.procs {
		disturbed := p.action == drain.Evict && (p.unit != "" || slices.ContainsFunc(group, func(d gpu.Device) bool { return slices.Contains(p.gpus, d.Info().Name) }))
		if !disturbed {
			require.Contains(t, after.procs, pid, "%s (pid %d) was neither evictable nor on the reset group", p.command, pid)
		}
	}
	for _, p := range before.pods {
		require.True(t, slices.Contains(after.pods, p) || slices.Contains(after.crashLooping, p), "evicted pod %s came back or waits for its GPU", p)
	}
	if !slices.Contains(slices.Collect(maps.Values(after.cordoned)), true) {
		require.Empty(t, after.crashLooping, "nothing crash-loops once every GPU is open")
	}

	switch {
	case s.dryRun:
		require.Equal(t, before.cordoned, after.cordoned, "a dry run changes nothing")
		require.Equal(t, before.resets, after.resets, "a dry run changes nothing")
		require.Equal(t, slices.Sorted(maps.Keys(before.procs)), slices.Sorted(maps.Keys(after.procs)), "a dry run changes nothing")
	case err == nil:
		for _, d := range group {
			name := d.Info().Name
			require.Equal(t, before.cordoned[name], after.cordoned[name], "a reset GPU ends as it started: %s", name)
			require.NoError(t, d.Health(ctx), "%s healthy after a reset that succeeded", name)
		}
		groups := len(targets)
		if s.oneGroup {
			groups = 1
		}
		require.Equal(t, groups, sum(after.resets)-sum(before.resets), "each reset group was reset once")
	case !host.resetCalled.Load():
		for _, d := range group {
			name := d.Info().Name
			require.Equal(t, before.cordoned[name], after.cordoned[name], "a refused reset undoes its cordon on %s", name)
			require.Equal(t, before.resets[name], after.resets[name])
		}
	default:
		for _, d := range group {
			require.True(t, after.cordoned[d.Info().Name], "a failed reset leaves %s cordoned", d.Info().Name)
		}
	}
}

func sum(resets map[string]int) (n int) {
	for _, r := range resets {
		n += r
	}
	return n
}

func pick(all []gpu.Device, indices []int) []gpu.Device {
	out := make([]gpu.Device, 0, len(indices))
	for _, i := range indices {
		out = append(out, all[i])
	}
	return out
}

type proc struct {
	command, unit string
	gpus          []string
	action        drain.Action
}

type snapshot struct {
	cordoned     map[string]bool
	leased       []string
	resets       map[string]int
	procs        map[int]proc
	blockedOn    []string
	pods         []string
	crashLooping []string
	dcgm         bool
}

func snap(t *testing.T, e *emulator, h drain.Helper, all []gpu.Device) snapshot {
	t.Helper()
	ctx := context.Background()
	s := snapshot{cordoned: map[string]bool{}, resets: map[string]int{}, procs: map[int]proc{}}
	names := map[string]string{}
	var files []gpu.DeviceFile
	for _, d := range all {
		info := d.Info()
		names[info.File.Path] = info.Name
		files = append(files, info.File)
		cordoned, err := e.host.Cordoned(ctx, info.File)
		require.NoError(t, err)
		s.cordoned[info.Name] = cordoned
		leased, err := e.host.Leased(d)
		require.NoError(t, err)
		if leased {
			s.leased = append(s.leased, info.Name)
		}
		s.resets[info.Name], err = e.host.ResetCount(d)
		require.NoError(t, err)
	}
	holders, err := e.host.Holders(ctx, files)
	require.NoError(t, err)
	for _, holder := range holders {
		name := names[holder.Path]
		action := h.Classify(holder)
		p := s.procs[holder.PID]
		p.command, p.unit, p.action = holder.Command, holder.Unit, action
		p.gpus = append(p.gpus, name)
		s.procs[holder.PID] = p
		if action == drain.Block && !slices.Contains(s.blockedOn, name) {
			s.blockedOn = append(s.blockedOn, name)
		}
		if holder.Pod != nil && action == drain.Evict {
			id := holder.Pod.Namespace + "/" + holder.Pod.Name + "/" + holder.Pod.Container
			if !slices.Contains(s.pods, id) {
				s.pods = append(s.pods, id)
			}
		}
	}
	s.crashLooping, err = e.host.CrashLooping()
	require.NoError(t, err)
	s.dcgm, err = e.host.UnitActive(fakenvidia.DCGM)
	require.NoError(t, err)
	return s
}

// chaosHost cancels the run at its cancelAt-th call, the way SIGINT can land
// anywhere, and records whether a reset began.
type chaosHost struct {
	fakenvidia.Host
	oneGroup    bool
	cancelAt    int64
	cancel      context.CancelFunc
	calls       atomic.Int64
	resetCalled atomic.Bool
}

func (h *chaosHost) step() {
	if h.calls.Add(1) == h.cancelAt {
		h.cancel()
	}
}

func (h *chaosHost) Devices(ctx context.Context) ([]gpu.Device, error) {
	h.step()
	all, err := h.Host.Devices(ctx)
	for i, d := range all {
		all[i] = chaosDevice{Device: d, h: h}
	}
	return all, err
}

func (h *chaosHost) Holders(ctx context.Context, files []gpu.DeviceFile) ([]gpu.Holder, error) {
	h.step()
	return h.Host.Holders(ctx, files)
}

func (h *chaosHost) Cordon(ctx context.Context, f gpu.DeviceFile, lease time.Duration) error {
	h.step()
	return h.Host.Cordon(ctx, f, lease)
}

func (h *chaosHost) Uncordon(ctx context.Context, f gpu.DeviceFile) error {
	h.step()
	return h.Host.Uncordon(ctx, f)
}

func (h *chaosHost) Cordoned(ctx context.Context, f gpu.DeviceFile) (bool, error) {
	h.step()
	return h.Host.Cordoned(ctx, f)
}

func (h *chaosHost) StopUnit(ctx context.Context, name string) error {
	h.step()
	return h.Host.StopUnit(ctx, name)
}

func (h *chaosHost) StartUnit(ctx context.Context, name string) error {
	h.step()
	return h.Host.StartUnit(ctx, name)
}

func (h *chaosHost) StopContainer(ctx context.Context, id string, grace time.Duration) error {
	h.step()
	return h.Host.StopContainer(ctx, id, grace)
}

type chaosDevice struct {
	gpu.Device
	h *chaosHost
}

func (d chaosDevice) Info() gpu.DeviceInfo {
	info := d.Device.Info()
	if d.h.oneGroup {
		info.ResetGroup = "hive"
	}
	return info
}

func (d chaosDevice) Reset(ctx context.Context) error {
	d.h.step()
	d.h.resetCalled.Store(true)
	return d.Device.Reset(ctx)
}

func (d chaosDevice) Health(ctx context.Context) error {
	d.h.step()
	return d.Device.Health(ctx)
}
