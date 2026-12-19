// Package drain cordons, drains, uncordons and resets GPUs on any gpu.Host,
// the way k8s.io/kubectl/pkg/drain does for nodes.
package drain

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"k8s.io/apimachinery/pkg/labels"

	"github.com/sugarraysam/gpuzap/drain/internal/kind"
	"github.com/sugarraysam/gpuzap/gpu"
)

// cleanupTimeout bounds how long an interrupted run spends putting the host back.
const cleanupTimeout = time.Minute

// restore runs fn under a context that outlives ctx, so a run interrupted by
// a signal still settles its cordons and restarts the units it stopped.
func restore(ctx context.Context, fn func(context.Context) error) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cleanupTimeout)
	defer cancel()
	return fn(ctx)
}

// DefaultLease is how long the cordons a Drain takes outlive a run
// that dies before it finishes.
const DefaultLease = 15 * time.Second

type Helper struct {
	Host gpu.Host
	// Log receives what a run does, one record per step; nil discards it.
	Log *slog.Logger
	// Timeout bounds how long Drain waits for evicted holders to let go.
	Timeout      time.Duration
	PollInterval time.Duration
	// Lease overrides DefaultLease. A running Drain renews its
	// cordons every third of it; when the run ends they become permanent.
	Lease time.Duration
	// Pods picks the Kubernetes containers a drain stops or leaves.
	Pods PodPolicy
	// GracePeriod overrides each pod's terminationGracePeriodSeconds when above zero.
	GracePeriod time.Duration
	// LockTimeout bounds how long a run waits for another to release the host
	// lock. Zero waits until ctx is done.
	LockTimeout time.Duration
	// Observer, when set, sees each phase of a run start and end.
	Observer PhaseObserver
	// UnloadModules lets a drain unload the kernel modules in the vendor's
	// HolderPolicy.UnloadModules that hold the GPUs; the last undrain loads
	// them again. While one is out, it is out for every GPU of the host.
	UnloadModules bool

	held bool
}

// ErrPartialResetGroup is the error Reset returns when a device given shares
// its reset group with a device not given.
var ErrPartialResetGroup = errors.New("they reset together; name every GPU of the reset group, or all")

// PhaseObserver times or traces the phases of a run.
type PhaseObserver interface {
	// StartPhase is called as a phase starts, and the func it returns when
	// the phase ends, with its error. The phase runs under the context it
	// returns, so a tracer can open a span per phase.
	StartPhase(ctx context.Context, phase Phase, devices []gpu.Device) (context.Context, func(error))
}

// PhaseFunc is a PhaseObserver from a function.
type PhaseFunc func(ctx context.Context, phase Phase, devices []gpu.Device) (context.Context, func(error))

func (f PhaseFunc) StartPhase(ctx context.Context, phase Phase, devices []gpu.Device) (context.Context, func(error)) {
	return f(ctx, phase, devices)
}

// Phase is one step of a run: a drain takes lock, cordon and drain; a reset
// takes lock, reset, health and after_reset, and with ResetOptions.Drain
// cordon and drain before them and uncordon after; an uncordon takes lock
// and uncordon.
type Phase string

const (
	PhaseLock   Phase = "lock"
	PhaseCordon Phase = "cordon"
	PhaseDrain  Phase = "drain"
	PhaseReset  Phase = "reset"
	PhaseHealth Phase = "health"
	// PhaseAfterReset is ResetOptions.AfterReset running.
	PhaseAfterReset Phase = "after_reset"
	PhaseUncordon   Phase = "uncordon"
)

func (h Helper) phase(ctx context.Context, p Phase, devices []gpu.Device, run func(context.Context) error) error {
	if h.Observer == nil {
		return run(ctx)
	}
	ctx, end := h.Observer.StartPhase(ctx, p, devices)
	err := run(ctx)
	end(err)
	return err
}

// DefaultGracePeriod is Kubernetes' default terminationGracePeriodSeconds.
const DefaultGracePeriod = 30 * time.Second

// PodPolicy picks Kubernetes containers by label selector, over the pod's
// labels and the gpu.*Label keys. A nil selector picks nothing; Keep wins.
// An evicted container restarts in place only under restartPolicy Always.
type PodPolicy struct {
	Evict labels.Selector
	Keep  labels.Selector
}

func (p PodPolicy) classify(pod gpu.Pod) Action {
	set := labels.Set{
		gpu.PodNamespaceLabel:  pod.Namespace,
		gpu.PodNameLabel:       pod.Name,
		gpu.PodUIDLabel:        pod.UID,
		gpu.ContainerNameLabel: pod.Container,
	}
	for k, v := range pod.Labels {
		if _, kubelet := set[k]; !kubelet {
			set[k] = v
		}
	}
	switch {
	case p.Keep != nil && p.Keep.Matches(set):
		return Keep
	case p.Evict != nil && p.Evict.Matches(set):
		return Evict
	default:
		return Block
	}
}

type Action string

const (
	Keep  Action = "keep"
	Evict Action = "evict"
	Block Action = "block"
)

// BlockedError lists the holders a drain refuses to touch. The GPUs stay cordoned.
type BlockedError struct {
	Holders []string
}

func (e *BlockedError) Error() string {
	return "cannot drain: " + strings.Join(e.Holders, "; ")
}

// Cordon, Uncordon, Drain and Reset each hold the host lock while they run,
// so a second run waits for the first.
// WithLock takes the host lock and runs op with a Helper that holds it, so op
// lists the devices only once no other run is mid-reset: a GPU being reset
// is missing from the driver's list, or fails to read (vendors/nvidia
// ASSUMPTIONS.md N4).
func (h Helper) WithLock(ctx context.Context, op func(Helper) error) error {
	return h.locked(ctx, func() error {
		h.held = true
		return op(h)
	})
}

func (h Helper) locked(ctx context.Context, op func() error) error {
	if h.held {
		return op()
	}
	var unlock func() error
	err := h.phase(ctx, PhaseLock, nil, func(ctx context.Context) (err error) {
		unlock, err = h.lock(ctx)
		return err
	})
	if err != nil {
		return err
	}
	return errors.Join(op(), unlock())
}

var lockNotice = time.Second

func (h Helper) lock(ctx context.Context) (func() error, error) {
	if h.LockTimeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, h.LockTimeout)
		defer cancel()
	}
	type locked struct {
		unlock func() error
		err    error
	}
	got := make(chan locked, 1)
	go func() {
		unlock, err := h.Host.Lock(ctx)
		got <- locked{unlock, err}
	}()
	select {
	case l := <-got:
		return l.unlock, l.err
	case <-time.After(lockNotice):
		h.log().Info("waiting for another gpuzap run to release the host lock")
	}
	l := <-got
	return l.unlock, l.err
}

// Cordon cordons the devices until Uncordon.
func (h Helper) Cordon(ctx context.Context, devices []gpu.Device) error {
	return h.locked(ctx, func() error {
		_, err := h.cordon(ctx, devices, 0)
		return err
	})
}

// cordon cordons the devices that are not cordoned yet and returns them.
func (h Helper) cordon(ctx context.Context, devices []gpu.Device, lease time.Duration) (ours []gpu.Device, err error) {
	err = h.phase(ctx, PhaseCordon, devices, func(ctx context.Context) error {
		for _, d := range devices {
			info := d.Info()
			cordoned, err := h.Host.Cordoned(ctx, info.File)
			if err != nil {
				return err
			}
			if cordoned {
				h.log().Info("already cordoned", "gpu", info.Name)
				continue
			}
			if err := h.Host.Cordon(ctx, info.File, lease); err != nil {
				return fmt.Errorf("cordon %s: %w", info.Name, err)
			}
			ours = append(ours, d)
			h.log().Info("cordoned", "gpu", info.Name)
		}
		return nil
	})
	return ours, err
}

// leased cordons the devices with a lease it renews until settle, so the
// cordons lapse if this process dies. settle(true) makes them permanent;
// settle(false) leaves them for the caller to uncordon.
func (h Helper) leased(ctx context.Context, devices []gpu.Device) (ours []gpu.Device, settle func(ctx context.Context, keep bool) error, err error) {
	lease := cmp.Or(h.Lease, DefaultLease)
	ours, err = h.cordon(ctx, devices, lease)
	renewCtx, stop := context.WithCancel(ctx)
	var (
		wg       sync.WaitGroup
		renewErr error
	)
	wg.Go(func() {
		tick := time.NewTicker(lease / 3)
		defer tick.Stop()
		for {
			select {
			case <-renewCtx.Done():
				return
			case <-tick.C:
			}
			for _, d := range ours {
				if err := h.Host.Cordon(renewCtx, d.Info().File, lease); err != nil && renewCtx.Err() == nil {
					renewErr = fmt.Errorf("renew the cordon on %s: %w", d.Info().Name, err)
				}
			}
		}
	})
	settle = func(ctx context.Context, keep bool) error {
		stop()
		wg.Wait()
		errs := []error{renewErr}
		for _, d := range ours {
			if keep {
				errs = append(errs, h.Host.Cordon(ctx, d.Info().File, 0))
			}
		}
		return errors.Join(errs...)
	}
	return ours, settle, err
}

// Uncordon reopens the devices and starts the evictable units again.
func (h Helper) Uncordon(ctx context.Context, devices []gpu.Device) error {
	return h.locked(ctx, func() error { return h.uncordon(ctx, devices) })
}

func (h Helper) uncordon(ctx context.Context, devices []gpu.Device) error {
	return h.phase(ctx, PhaseUncordon, devices, func(ctx context.Context) error {
		for _, d := range devices {
			info := d.Info()
			if err := h.Host.Uncordon(ctx, info.File); err != nil {
				return fmt.Errorf("uncordon %s: %w", info.Name, err)
			}
			h.log().Info("uncordoned", "gpu", info.Name)
		}
		if err := h.reattach(ctx, devices); err != nil {
			return err
		}
		last, err := h.noneCordoned(ctx)
		if err != nil {
			return err
		}
		// In reverse of the drain: units and pods start with the device nodes the modules make.
		for _, k := range slices.Backward(kind.All(h.env())) {
			if err := k.Undrain(ctx, last); err != nil {
				return err
			}
		}
		return nil
	})
}

// reattach asks the vendor's daemons to open each uncordoned device none of
// them holds (vendors/nvidia ASSUMPTIONS.md N16); after a reset under a full
// cordon they hold none (N10), so the vendor says whether one runs.
func (h Helper) reattach(ctx context.Context, devices []gpu.Device) error {
	all, err := h.Host.Devices(ctx)
	if err != nil {
		return err
	}
	holders, err := h.Host.Holders(ctx, files(all))
	if err != nil {
		return err
	}
	for _, d := range devices {
		r, ok := d.(gpu.Reattacher)
		if !ok {
			continue
		}
		info := d.Info()
		if h.vendorHolds(holders, info.File.Path) {
			continue
		}
		err := r.Reattach(ctx)
		switch {
		case errors.Is(err, errors.ErrUnsupported):
		case err != nil:
			h.log().Warn("the vendor's daemons may not open the GPU again", "gpu", info.Name, "err", err)
		default:
			attrs := []any{"gpu", info.Name}
			if who := h.detached(holders, info.File.Path); len(who) > 0 {
				attrs = append(attrs, "daemons", who)
			}
			h.log().Info("asking the vendor's daemons to open the GPU again", attrs...)
		}
	}
	return nil
}

func (h Helper) vendorHolds(holders []gpu.Holder, path string) bool {
	policy := h.Host.HolderPolicy()
	return slices.ContainsFunc(holders, func(x gpu.Holder) bool {
		return x.Path == path && x.PID > 0 && kind.VendorDaemon(policy, x)
	})
}

// detached names, by unit since the kernel truncates a command, the vendor
// daemons that hold some GPU but not path.
func (h Helper) detached(holders []gpu.Holder, path string) []string {
	policy := h.Host.HolderPolicy()
	var out []string
	for _, holder := range holders {
		if holder.PID <= 0 || !kind.VendorDaemon(policy, holder) {
			continue
		}
		name := cmp.Or(holder.Unit, holder.Command)
		holds := slices.ContainsFunc(holders, func(x gpu.Holder) bool { return x.PID == holder.PID && x.Path == path })
		if !holds && !slices.Contains(out, name) {
			out = append(out, name)
		}
	}
	return out
}

func (h Helper) noneCordoned(ctx context.Context) (bool, error) {
	all, err := h.Host.Devices(ctx)
	if err != nil {
		return false, err
	}
	for _, d := range all {
		cordoned, err := h.Host.Cordoned(ctx, d.Info().File)
		if err != nil || cordoned {
			return false, err
		}
	}
	return true, nil
}

// Drain cordons the devices, stops the evictable units holding them and waits
// until only kept holders remain. Any other holder refuses the drain. The
// devices stay cordoned either way.
func (h Helper) Drain(ctx context.Context, devices []gpu.Device, dryRun bool) error {
	if dryRun {
		return h.evict(ctx, devices, true)
	}
	return h.locked(ctx, func() error {
		_, settle, err := h.leased(ctx, devices)
		if err == nil {
			err = h.drain(ctx, devices)
		}
		return errors.Join(err, restore(ctx, func(ctx context.Context) error { return settle(ctx, true) }))
	})
}

func (h Helper) drain(ctx context.Context, devices []gpu.Device) error {
	return h.phase(ctx, PhaseDrain, devices, func(ctx context.Context) error { return h.evict(ctx, devices, false) })
}

// evict releases each kind of holder in turn, then waits for them to let go.
func (h Helper) evict(ctx context.Context, devices []gpu.Device, dryRun bool) error {
	c, err := h.holders(ctx, devices)
	if err != nil {
		return err
	}
	var blocked []string
	kept := keptContainers(c.holders)
	for _, holder := range c.holders {
		switch {
		case holder.Action == kind.Block:
			blocked = append(blocked, describe(devices, holder.Holder))
		case holder.Action == kind.Evict && holder.Container != "" && kept[holder.Container] != "":
			blocked = append(blocked, describe(devices, holder.Holder)+", which shares its container with "+kept[holder.Container])
		}
	}
	if len(blocked) > 0 {
		return &BlockedError{Holders: blocked}
	}
	for _, k := range c.kinds {
		if err := k.Drain(ctx, kind.Of(c.holders, k), dryRun); err != nil {
			return err
		}
	}
	if dryRun {
		return nil
	}
	if err := h.waitReleased(ctx, devices); err != nil {
		return err
	}
	for _, d := range devices {
		h.log().Info("drained", "gpu", d.Info().Name)
	}
	return nil
}

// keptContainers: stopping a driver container unloads the driver for every GPU (fakehost ASSUMPTIONS.md A17).
func keptContainers(holders []kind.Holder) map[string]string {
	kept := map[string]string{}
	for _, holder := range holders {
		if holder.Container != "" && holder.Action == kind.Keep {
			kept[holder.Container] = holder.Command
		}
	}
	return kept
}

// ResetOptions picks what Reset does around the reset itself.
type ResetOptions struct {
	// DryRun checks that the devices could be reset, and changes nothing.
	// With Drain, it checks what the drain would stop instead of whether
	// they are drained.
	DryRun bool
	// Drain drains the devices first and, after a good reset, uncordons every
	// one of them, all under one hold of the host lock. When it stops before
	// the reset, it uncordons the devices it cordoned, which restarts what it
	// stopped; a failed reset leaves them cordoned.
	Drain bool
	// AfterReset runs after a good reset, with the devices still cordoned and
	// the host lock held. Its error leaves them cordoned.
	AfterReset func(ctx context.Context, devices []gpu.Device) error
}

// Reset resets the devices and checks their health. Without opts.Drain, each
// device must be cordoned and held by nothing but the vendor's daemons, as
// Drain leaves it; otherwise Reset refuses before touching anything, and the
// devices stay cordoned whatever happens, until Uncordon.
func (h Helper) Reset(ctx context.Context, devices []gpu.Device, opts ResetOptions) error {
	switch {
	case opts.DryRun && opts.Drain:
		if err := h.resettable(ctx, devices); err != nil {
			return err
		}
		if err := h.evict(ctx, devices, true); err != nil {
			return err
		}
		h.log().Info("would reset", "gpus", nameList(devices), "dry_run", true)
		return nil
	case opts.DryRun:
		return h.reset(ctx, devices, true)
	case opts.Drain:
		return h.locked(ctx, func() error { return h.drainReset(ctx, devices, opts.AfterReset) })
	default:
		return h.locked(ctx, func() error {
			if err := h.reset(ctx, devices, false); err != nil {
				return err
			}
			return h.afterReset(ctx, devices, opts.AfterReset)
		})
	}
}

func (h Helper) reset(ctx context.Context, devices []gpu.Device, dryRun bool) error {
	if err := h.resettable(ctx, devices); err != nil {
		return err
	}
	if err := h.ready(ctx, devices); err != nil {
		return err
	}
	if dryRun {
		h.log().Info("would reset", "gpus", nameList(devices), "dry_run", true)
		return nil
	}
	if err := h.resetAndCheck(ctx, devices); err != nil {
		return err
	}
	h.log().Info("reset", "gpus", nameList(devices))
	return nil
}

func (h Helper) drainReset(ctx context.Context, devices []gpu.Device, after func(context.Context, []gpu.Device) error) error {
	if err := h.resettable(ctx, devices); err != nil {
		return err
	}
	ours, settle, err := h.leased(ctx, devices)
	if err == nil {
		err = h.drain(ctx, devices)
	}
	if err == nil {
		err = h.ready(ctx, devices)
	}
	if err != nil {
		return h.reopen(ctx, ours, settle, err)
	}
	// Settled before the reset: a lapsed lease would reopen a GPU half reset.
	if err := restore(ctx, func(ctx context.Context) error { return settle(ctx, true) }); err != nil {
		return err
	}
	if err := h.resetAndCheck(ctx, devices); err != nil {
		return err
	}
	h.log().Info("reset", "gpus", nameList(devices))
	if err := h.afterReset(ctx, devices, after); err != nil {
		return err
	}
	return restore(ctx, func(ctx context.Context) error { return h.uncordon(ctx, devices) })
}

// reopen undoes a drain that stopped before the reset. It leaves cordoned the
// devices that were cordoned before the run.
func (h Helper) reopen(ctx context.Context, ours []gpu.Device, settle func(context.Context, bool) error, cause error) error {
	return restore(ctx, func(ctx context.Context) error {
		err := settle(ctx, false)
		if len(ours) > 0 {
			err = errors.Join(err, h.uncordon(ctx, ours))
		}
		return errors.Join(cause, err)
	})
}

func (h Helper) afterReset(ctx context.Context, devices []gpu.Device, after func(context.Context, []gpu.Device) error) error {
	if after == nil {
		return nil
	}
	return h.phase(ctx, PhaseAfterReset, devices, func(ctx context.Context) error { return after(ctx, devices) })
}

// resettable checks what a reset needs whether or not the devices are drained.
func (h Helper) resettable(ctx context.Context, devices []gpu.Device) error {
	for _, d := range devices {
		if d.Info().ResetGroup == "" {
			return fmt.Errorf("cannot reset %s: which GPUs a reset takes down with it is unknown: %w", d.Info().Name, errors.ErrUnsupported)
		}
	}
	all, err := h.Host.Devices(ctx)
	if err != nil {
		return err
	}
	if left := outside(all, devices); len(left) > 0 {
		return fmt.Errorf("cannot reset %s without %s: %w", names(devices), names(left), ErrPartialResetGroup)
	}
	return nil
}

// ErrNotDrained is the error Reset returns when a device is not cordoned, or
// something other than the vendor's daemons holds it.
var ErrNotDrained = errors.New("drain it first")

func (h Helper) ready(ctx context.Context, devices []gpu.Device) error {
	var problems []string
	for _, d := range devices {
		cordoned, err := h.Host.Cordoned(ctx, d.Info().File)
		if err != nil {
			return err
		}
		if !cordoned {
			problems = append(problems, d.Info().Name+" is not cordoned")
		}
	}
	c, err := h.holders(ctx, devices)
	if err != nil {
		return err
	}
	for _, holder := range c.holders {
		if holder.Action != kind.Keep {
			problems = append(problems, describe(devices, holder.Holder))
		}
	}
	if len(problems) > 0 {
		return fmt.Errorf("cannot reset: %s: %w", strings.Join(problems, "; "), ErrNotDrained)
	}
	return nil
}

// resetAndCheck runs exempt from the cordon, since the reset tool and the
// health check may open the cordoned devices themselves.
func (h Helper) resetAndCheck(ctx context.Context, group []gpu.Device) (err error) {
	release, err := h.Host.Exempt(ctx)
	if err != nil {
		return fmt.Errorf("exempt gpuzap from the cordon: %w", err)
	}
	defer func() { err = errors.Join(err, release()) }()
	err = h.phase(ctx, PhaseReset, group, func(ctx context.Context) error {
		reset := map[string]bool{}
		for _, d := range group {
			info := d.Info()
			if reset[info.ResetGroup] {
				continue
			}
			reset[info.ResetGroup] = true
			if err := d.Reset(ctx); err != nil {
				return fmt.Errorf("reset %s: %w", info.Name, err)
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	// Together, the checks bring up once the GPUs nothing holds after the reset (vendors/nvidia ASSUMPTIONS.md N18).
	return h.phase(ctx, PhaseHealth, group, func(ctx context.Context) error {
		errs := make([]error, len(group))
		var wg sync.WaitGroup
		for i, d := range group {
			wg.Go(func() {
				if err := d.Health(ctx); err != nil {
					errs[i] = fmt.Errorf("%s unhealthy after reset: %w", d.Info().Name, err)
				}
			})
		}
		wg.Wait()
		return errors.Join(errs...)
	})
}

func (h Helper) waitReleased(ctx context.Context, devices []gpu.Device) error {
	timeout, poll := h.Timeout, h.PollInterval
	if timeout == 0 {
		timeout = 30 * time.Second
	}
	if poll == 0 {
		poll = 500 * time.Millisecond
	}
	wait, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	for {
		c, err := h.holders(wait, devices)
		if err != nil {
			return err
		}
		var left []string
		for _, holder := range c.holders {
			if holder.Action != kind.Keep {
				left = append(left, describe(devices, holder.Holder))
			}
		}
		if len(left) == 0 {
			return nil
		}
		select {
		case <-wait.Done():
			if err := ctx.Err(); err != nil {
				return fmt.Errorf("interrupted waiting for %s: %w", strings.Join(left, "; "), err)
			}
			return fmt.Errorf("timed out after %s waiting for %s", timeout, strings.Join(left, "; "))
		case <-time.After(poll):
		}
	}
}

func (h Helper) log() *slog.Logger {
	if h.Log == nil {
		return slog.New(slog.DiscardHandler)
	}
	return h.Log
}

// outside returns the devices that reset with devices but are not among them.
func outside(all, devices []gpu.Device) []gpu.Device {
	groups := map[string]bool{}
	for _, d := range devices {
		groups[d.Info().ResetGroup] = true
	}
	var out []gpu.Device
	for _, d := range all {
		if groups[d.Info().ResetGroup] && !slices.ContainsFunc(devices, func(n gpu.Device) bool { return n.Info().Name == d.Info().Name }) {
			out = append(out, d)
		}
	}
	return out
}

func files(devices []gpu.Device) []gpu.DeviceFile {
	out := make([]gpu.DeviceFile, len(devices))
	for i, d := range devices {
		out[i] = d.Info().File
	}
	return out
}

func names(devices []gpu.Device) string {
	return strings.Join(nameList(devices), ", ")
}

func nameList(devices []gpu.Device) []string {
	out := make([]string, len(devices))
	for i, d := range devices {
		out[i] = d.Info().Name
	}
	return out
}

func describe(devices []gpu.Device, holder gpu.Holder) string {
	name := holder.Path
	for _, d := range devices {
		if d.Info().File.Path == holder.Path {
			name = d.Info().Name
		}
	}
	if holder.Module != "" {
		s := name + " held by kernel module " + holder.Module
		if holder.Note != "" {
			s += " (" + holder.Note + ")"
		}
		return s
	}
	s := fmt.Sprintf("%s held by pid %d (%s)", name, holder.PID, holder.Command)
	switch {
	case holder.Unit != "":
		s += " in unit " + holder.Unit
	case holder.Pod != nil:
		s += " in " + kind.PodName(*holder.Pod)
	case holder.Container != "":
		s += " in container " + ShortID(holder.Container)
	}
	if holder.Note != "" {
		s += " (" + holder.Note + ")"
	}
	return s
}

func ShortID(container string) string {
	if len(container) > 12 {
		return container[:12]
	}
	return container
}
