// Package engine runs gpuzap operations against a gpu.Host.
//
// An operation returns an error only when it could not be understood (an
// unknown GPU). Everything else, refusals included, is in the v1.Report.
package engine

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	v1 "github.com/sugarraysam/gpuzap/api/v1"
	"github.com/sugarraysam/gpuzap/gpu"
)

type Engine struct {
	host   gpu.Host
	policy Policy
	now    func() time.Time
	notify func(v1.Event)
}

type Option func(*Engine)

func WithPolicy(p Policy) Option { return func(e *Engine) { e.policy = p } }

func WithClock(now func() time.Time) Option { return func(e *Engine) { e.now = now } }

// WithObserver streams every event as it happens, for progress output.
func WithObserver(fn func(v1.Event)) Option { return func(e *Engine) { e.notify = fn } }

func New(host gpu.Host, opts ...Option) *Engine {
	e := &Engine{host: host, policy: DefaultPolicy(), now: time.Now, notify: func(v1.Event) {}}
	for _, o := range opts {
		o(e)
	}
	return e
}

// List reports the state of the selected GPUs, or of every GPU when args is empty.
func (e *Engine) List(ctx context.Context, args []string) ([]v1.GPUStatus, error) {
	all, err := e.host.Vendor.GPUs(ctx)
	if err != nil {
		return nil, err
	}
	sel := all
	if len(args) > 0 {
		if sel, err = gpu.Select(all, args); err != nil {
			return nil, err
		}
	}
	cordons, err := e.host.Gate.Cordons(ctx)
	if err != nil {
		return nil, err
	}
	evictions, err := e.host.Evictor.Evictions(ctx)
	if err != nil {
		return nil, err
	}
	holders, err := e.holders(ctx, sel)
	if err != nil {
		return nil, err
	}
	out := make([]v1.GPUStatus, len(sel))
	for i, g := range sel {
		settings, err := e.host.Vendor.Snapshot(ctx, g)
		if err != nil {
			return nil, err
		}
		st := v1.GPUStatus{GPU: g, Settings: settings, Holders: []v1.HolderStatus{}}
		if j := slices.IndexFunc(cordons, func(c v1.Cordon) bool { return c.GPU == g.BDF }); j >= 0 {
			st.Cordon = &cordons[j]
		}
		for _, h := range holders {
			if slices.Contains(h.GPUs, g.Name()) {
				st.Holders = append(st.Holders, h)
			}
		}
		for _, ev := range evictions {
			if slices.Contains(ev.GPUs, g.BDF) {
				st.Evictions = append(st.Evictions, ev)
			}
		}
		out[i] = st
	}
	return out, nil
}

// Holders reports who holds the selected GPUs and what a drain would do with each.
func (e *Engine) Holders(ctx context.Context, args []string) ([]v1.HolderStatus, error) {
	all, err := e.host.Vendor.GPUs(ctx)
	if err != nil {
		return nil, err
	}
	sel := all
	if len(args) > 0 {
		if sel, err = gpu.Select(all, args); err != nil {
			return nil, err
		}
	}
	return e.holders(ctx, sel)
}

func (e *Engine) Cordon(ctx context.Context, args []string, reason string) (v1.Report, error) {
	r, sel, err := e.begin(ctx, v1.OpCordon, false, args)
	if err != nil || r.done() {
		return r.report, err
	}
	defer r.release()
	r.phase = v1.PhaseCordoning
	if _, err := r.cordon(ctx, sel, reason); err != nil {
		return r.hostError(err), nil
	}
	return r.succeed(), nil
}

// Uncordon reopens the GPUs and restarts the units gpuzap evicted from them.
func (e *Engine) Uncordon(ctx context.Context, args []string) (v1.Report, error) {
	r, sel, err := e.begin(ctx, v1.OpUncordon, false, args)
	if err != nil || r.done() {
		return r.report, err
	}
	defer r.release()
	r.phase = v1.PhaseRestoring
	if err := r.uncordon(ctx, sel, sel); err != nil {
		return r.hostError(err), nil
	}
	if err := r.restoreUnits(ctx, sel); err != nil {
		return r.fail(v1.FailureRestoreFailed, "%v", err), nil
	}
	return r.succeed(), nil
}

type DrainOptions struct {
	DryRun bool
	Reason string
}

// Drain cordons the GPUs and evicts what policy allows. Like kubectl drain, the
// GPUs stay cordoned afterwards, even when the drain is refused.
func (e *Engine) Drain(ctx context.Context, args []string, o DrainOptions) (v1.Report, error) {
	r, sel, err := e.begin(ctx, v1.OpDrain, o.DryRun, args)
	if err != nil || r.done() {
		return r.report, err
	}
	defer r.release()
	if !o.DryRun {
		r.phase = v1.PhaseCordoning
		if _, err := r.cordon(ctx, sel, cmp.Or(o.Reason, "gpuzap drain")); err != nil {
			return r.hostError(err), nil
		}
	}
	r.phase = v1.PhaseDraining
	if refused := r.drain(ctx, sel, o.DryRun); refused {
		return r.report, nil
	}
	for _, g := range sel {
		r.event(g.Name(), "drained")
	}
	return r.succeed(), nil
}

type ResetOptions struct {
	DryRun bool
	// KeepCordoned leaves the GPUs cordoned and the evicted units stopped after a successful reset.
	KeepCordoned bool
}

// Reset cordons, drains, resets, verifies and restores every reset domain the
// GPUs belong to. A refusal before the reset undoes the cordon; a failure after
// it leaves the domain cordoned for whoever escalates.
func (e *Engine) Reset(ctx context.Context, args []string, o ResetOptions) (v1.Report, error) {
	r, sel, err := e.begin(ctx, v1.OpReset, o.DryRun, args)
	if err != nil || r.done() {
		return r.report, err
	}
	defer r.release()

	domains, err := e.host.Vendor.Domains(ctx, sel)
	if errors.Is(err, gpu.ErrDomainUnsupported) {
		return r.fail(v1.FailureDomainUnsupported, "%v", err), nil
	}
	if err != nil {
		return r.hostError(err), nil
	}
	targets, err := r.widen(ctx, sel, domains)
	if err != nil {
		return r.hostError(err), nil
	}

	var ours []v1.GPU
	if !o.DryRun {
		r.phase = v1.PhaseCordoning
		if ours, err = r.cordon(ctx, targets, "gpuzap reset"); err != nil {
			return r.hostError(err), nil
		}
	}
	r.phase = v1.PhaseDraining
	if refused := r.drain(ctx, targets, o.DryRun); refused || o.DryRun {
		if refused && !o.DryRun {
			r.rollback(ctx, targets, ours)
		}
		return r.finish(), nil
	}

	r.phase = v1.PhaseResetting
	r.report.Snapshots = map[v1.BDF]v1.Settings{}
	for _, g := range targets {
		s, err := e.host.Vendor.Snapshot(ctx, g)
		if err != nil {
			r.rollback(ctx, targets, ours)
			return r.hostError(err), nil
		}
		r.report.Snapshots[g.BDF] = s
	}
	for _, d := range domains {
		if err := e.host.Vendor.Reset(ctx, d); err != nil {
			return r.fail(v1.FailureResetRejected, "domain/%s: %v", d.ID, err), nil
		}
		r.event("domain/"+d.ID, "reset")
	}

	r.phase = v1.PhaseVerifying
	if msg := r.verify(ctx, targets); msg != "" {
		return r.fail(v1.FailurePostResetUnhealthy, "%s", msg), nil
	}

	r.phase = v1.PhaseRestoring
	if o.KeepCordoned {
		r.event("reset", "GPUs stay cordoned and evicted units stay stopped until uncordon")
		return r.succeed(), nil
	}
	if err := r.uncordon(ctx, targets, ours); err != nil {
		return r.hostError(err), nil
	}
	if err := r.restoreUnits(ctx, targets); err != nil {
		r.event("reset", "units not restarted, retry with uncordon: %v", err)
	}
	return r.succeed(), nil
}

type run struct {
	e      *Engine
	report v1.Report
	phase  v1.Phase
	unlock func() error
}

func (e *Engine) begin(ctx context.Context, op v1.Operation, dryRun bool, args []string) (*run, []v1.GPU, error) {
	r := &run{
		e:      e,
		phase:  v1.PhaseResolving,
		unlock: func() error { return nil },
		report: v1.Report{
			TypeMeta:  v1.TypeMeta{APIVersion: v1.APIVersion, Kind: "Report"},
			Operation: op,
			DryRun:    dryRun,
			GPUs:      []string{},
			Events:    []v1.Event{},
			StartedAt: e.now().UTC(),
		},
	}
	all, err := e.host.Vendor.GPUs(ctx)
	if err != nil {
		r.hostError(err)
		return r, nil, nil
	}
	sel, err := gpu.Select(all, args)
	if err != nil {
		return r, nil, err
	}
	r.report.GPUs = gpu.Names(sel)
	if dryRun {
		return r, sel, nil
	}
	owner := "gpuzap " + strings.ToLower(string(op)) + " " + strings.Join(r.report.GPUs, ",")
	unlock, err := e.host.Lock.TryLock(ctx, owner)
	if errors.Is(err, gpu.ErrBusy) {
		r.fail(v1.FailureBusy, "%v", err)
		return r, nil, nil
	}
	if err != nil {
		r.hostError(err)
		return r, nil, nil
	}
	r.unlock = unlock
	return r, sel, nil
}

func (r *run) release() { _ = r.unlock() }

func (r *run) done() bool { return r.report.Phase != "" }

func (r *run) event(object, format string, args ...any) {
	ev := v1.Event{Time: r.e.now().UTC(), Phase: r.phase, Object: object, Message: fmt.Sprintf(format, args...)}
	r.report.Events = append(r.report.Events, ev)
	r.e.notify(ev)
}

func (r *run) fail(class v1.FailureClass, format string, args ...any) v1.Report {
	r.report.Failure = &v1.Failure{Class: class, Phase: r.phase, Message: fmt.Sprintf(format, args...)}
	r.report.Phase = v1.PhaseFailed
	r.report.FinishedAt = r.e.now().UTC()
	return r.report
}

func (r *run) hostError(err error) v1.Report { return r.fail(v1.FailureHostError, "%v", err) }

func (r *run) succeed() v1.Report {
	r.report.Phase = v1.PhaseSucceeded
	r.report.FinishedAt = r.e.now().UTC()
	return r.report
}

func (r *run) finish() v1.Report {
	if r.done() {
		return r.report
	}
	return r.succeed()
}

// widen turns the selected GPUs into every GPU of their domains, and says so when that grows the set.
func (r *run) widen(ctx context.Context, sel []v1.GPU, domains []v1.Domain) ([]v1.GPU, error) {
	r.report.Domains = domains
	all, err := r.e.host.Vendor.GPUs(ctx)
	if err != nil {
		return nil, err
	}
	var args []string
	for _, d := range domains {
		for _, b := range d.GPUs {
			args = append(args, string(b))
		}
	}
	targets, err := gpu.Select(all, args)
	if err != nil {
		return nil, err
	}
	if len(targets) > len(sel) {
		for _, d := range domains {
			r.event("domain/"+d.ID, "widened to %d GPUs: %s", len(d.GPUs), d.Reason)
		}
	}
	r.report.GPUs = gpu.Names(targets)
	return targets, nil
}

// cordon cordons gpus and returns those that were not cordoned before.
func (r *run) cordon(ctx context.Context, gpus []v1.GPU, reason string) ([]v1.GPU, error) {
	cordons, err := r.e.host.Gate.Cordons(ctx)
	if err != nil {
		return nil, err
	}
	var ours []v1.GPU
	for _, g := range gpus {
		if slices.ContainsFunc(cordons, func(c v1.Cordon) bool { return c.GPU == g.BDF }) {
			r.event(g.Name(), "already cordoned")
			continue
		}
		if err := r.e.host.Gate.Cordon(ctx, g.BDF, reason); err != nil {
			return ours, err
		}
		ours = append(ours, g)
		r.event(g.Name(), "cordoned")
	}
	return ours, nil
}

// uncordon uncordons the gpus that are in ours; the rest were cordoned by someone else.
func (r *run) uncordon(ctx context.Context, gpus, ours []v1.GPU) error {
	cordons, err := r.e.host.Gate.Cordons(ctx)
	if err != nil {
		return err
	}
	for _, g := range gpus {
		if !slices.ContainsFunc(ours, func(o v1.GPU) bool { return o.BDF == g.BDF }) {
			r.event(g.Name(), "stays cordoned: it was cordoned before this run")
			continue
		}
		if !slices.ContainsFunc(cordons, func(c v1.Cordon) bool { return c.GPU == g.BDF }) {
			r.event(g.Name(), "already uncordoned")
			continue
		}
		if err := r.e.host.Gate.Uncordon(ctx, g.BDF); err != nil {
			return err
		}
		r.event(g.Name(), "uncordoned")
	}
	return nil
}

func (r *run) restoreUnits(ctx context.Context, gpus []v1.GPU) error {
	restored, err := r.e.host.Evictor.Restore(ctx, gpu.BDFs(gpus))
	for _, ev := range restored {
		r.event("unit/"+ev.Unit, "restarted")
	}
	return err
}

func (r *run) rollback(ctx context.Context, targets, ours []v1.GPU) {
	if len(ours) == 0 {
		return
	}
	if err := r.uncordon(ctx, targets, ours); err != nil {
		r.event("rollback", "uncordon failed: %v", err)
		return
	}
	if err := r.restoreUnits(ctx, ours); err != nil {
		r.event("rollback", "units not restarted: %v", err)
	}
}

// drain evicts what policy allows and waits for the GPUs to be free.
// It reports whether the drain was refused; the refusal is in r.report.
func (r *run) drain(ctx context.Context, gpus []v1.GPU, dryRun bool) (refused bool) {
	hs, err := r.e.holders(ctx, gpus)
	if err != nil {
		r.hostError(err)
		return true
	}
	r.report.Holders = hs
	if class, blocking := worstBlock(hs); class != "" {
		r.fail(class, "%s", describe(blocking))
		return true
	}
	byName := map[string]v1.GPU{}
	for _, g := range gpus {
		byName[g.Name()] = g
	}
	evicted := map[string]bool{}
	for _, h := range hs {
		if h.Decision.Action != v1.ActionEvict || evicted[h.Owner()] {
			continue
		}
		evicted[h.Owner()] = true
		if dryRun {
			r.event(h.Owner(), "would be evicted from %s", strings.Join(h.GPUs, ","))
			continue
		}
		var bdfs []v1.BDF
		for _, n := range h.GPUs {
			bdfs = append(bdfs, byName[n].BDF)
		}
		if err := r.e.host.Evictor.Evict(ctx, h.Holder, bdfs); err != nil {
			r.hostError(fmt.Errorf("evict %s: %w", h.Owner(), err))
			return true
		}
		r.event(h.Owner(), "evicted (pid %d) from %s", h.PID, strings.Join(h.GPUs, ","))
	}
	if dryRun || len(evicted) == 0 {
		return false
	}
	return r.waitFree(ctx, gpus)
}

func (r *run) waitFree(ctx context.Context, gpus []v1.GPU) (refused bool) {
	deadline := time.Now().Add(r.e.policy.DrainTimeout)
	for {
		hs, err := r.e.holders(ctx, gpus)
		if err != nil {
			r.hostError(err)
			return true
		}
		r.report.Holders = hs
		if class, blocking := worstBlock(hs); class != "" {
			r.fail(class, "appeared during drain: %s", describe(blocking))
			return true
		}
		remaining := slices.DeleteFunc(slices.Clone(hs), func(h v1.HolderStatus) bool { return h.Decision.Action == v1.ActionKeep })
		if len(remaining) == 0 {
			return false
		}
		if time.Now().After(deadline) {
			r.fail(v1.FailureDrainTimeout, "still held after %s: %s", r.e.policy.DrainTimeout, describe(remaining))
			return true
		}
		select {
		case <-ctx.Done():
			r.hostError(ctx.Err())
			return true
		case <-time.After(r.e.policy.DrainPoll):
		}
	}
}

func (r *run) verify(ctx context.Context, targets []v1.GPU) string {
	after, err := r.e.host.Vendor.GPUs(ctx)
	if err != nil {
		return err.Error()
	}
	var problems []string
	for _, before := range targets {
		i := slices.IndexFunc(after, func(g v1.GPU) bool { return g.BDF == before.BDF })
		if i < 0 {
			problems = append(problems, before.Name()+" is gone after the reset")
			continue
		}
		now := after[i]
		switch {
		case now.UUID != before.UUID:
			problems = append(problems, fmt.Sprintf("%s came back as %s, was %s", now.Name(), now.UUID, before.UUID))
			continue
		case !now.Healthy():
			problems = append(problems, fmt.Sprintf("%s still unhealthy: %s", now.Name(), strings.Join(now.Faults, "; ")))
			continue
		}
		want := r.report.Snapshots[now.BDF]
		if err := r.e.host.Vendor.Apply(ctx, now, want); err != nil {
			problems = append(problems, fmt.Sprintf("%s: restore settings: %v", now.Name(), err))
			continue
		}
		got, err := r.e.host.Vendor.Snapshot(ctx, now)
		if err != nil || !maps.Equal(got, want) {
			problems = append(problems, fmt.Sprintf("%s: settings not restored: got %v, want %v", now.Name(), got, want))
			continue
		}
		r.event(now.Name(), "verified, settings restored")
	}
	return strings.Join(problems, "; ")
}

// holders runs the census for gpus and attributes each holder to the GPUs it holds.
func (e *Engine) holders(ctx context.Context, gpus []v1.GPU) ([]v1.HolderStatus, error) {
	var devs []v1.CharDev
	for _, g := range gpus {
		devs = append(devs, g.CharDevs...)
		if e.policy.SharedDevicesHoldGPU {
			devs = append(devs, g.Shared...)
		}
	}
	raw, err := e.host.Census.Holders(ctx, devs)
	if err != nil {
		return nil, err
	}
	out := []v1.HolderStatus{}
	for _, h := range raw {
		var held []string
		for _, g := range gpus {
			if holdsAny(h, g.CharDevs) || (e.policy.SharedDevicesHoldGPU && holdsAny(h, g.Shared)) {
				held = append(held, g.Name())
			}
		}
		if len(held) == 0 {
			continue
		}
		out = append(out, v1.HolderStatus{Holder: h, GPUs: held, Decision: e.policy.Decide(h, e.host.Vendor.IsVendorHolder(h))})
	}
	return out, nil
}

func holdsAny(h v1.Holder, devs []v1.CharDev) bool {
	return slices.ContainsFunc(h.CharDevs, func(c v1.CharDev) bool { return slices.ContainsFunc(devs, c.Same) })
}

func describe(hs []v1.HolderStatus) string {
	parts := make([]string, len(hs))
	for i, h := range hs {
		who := fmt.Sprintf("%s (pid %d %s)", h.Owner(), h.PID, h.Comm)
		if h.Kernel != "" {
			who = h.Owner()
		}
		parts[i] = fmt.Sprintf("%s holds %s: %s", who, strings.Join(h.GPUs, ","), h.Decision.Reason)
	}
	return strings.Join(parts, "; ")
}
