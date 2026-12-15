package cordon

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/cilium/ebpf"
	"github.com/cilium/ebpf/link"
	"golang.org/x/sys/unix"

	"github.com/sugarraysam/gpuzap/gpu"
)

const exemptPrefix = "gpuzap-exempt-"

func keyOf(f gpu.DeviceFile) cordonDevice { return cordonDevice{Major: f.Major, Minor: f.Minor} }

// maps are the program's two pinned maps. A pinned cordoned map means the
// program is attached: it is pinned last and unpinned first.
type maps struct {
	cordoned, exempt *ebpf.Map
}

func (m maps) Close() error { return errors.Join(m.cordoned.Close(), m.exempt.Close()) }

// lapsesAt is when a cordon taken now with lease lapses, on the clock
// bpf_ktime_get_boot_ns reads; 0 is never.
func lapsesAt(lease time.Duration) (uint64, error) {
	if lease <= 0 {
		return 0, nil
	}
	now, err := bootNanos()
	return now + uint64(lease), err
}

func bootNanos() (uint64, error) {
	var ts unix.Timespec
	if err := unix.ClockGettime(unix.CLOCK_BOOTTIME, &ts); err != nil {
		return 0, err
	}
	return uint64(ts.Nano()), nil //nolint:gosec // boot time is positive
}

func lapsed(at, now uint64) bool { return at != 0 && now >= at }

func (c Cordoner) Cordon(_ context.Context, f gpu.DeviceFile, lease time.Duration) error {
	unlock, err := c.lock(true)
	if err != nil {
		return err
	}
	defer unlock()
	m, err := c.load()
	if err != nil {
		return err
	}
	defer m.Close()
	at, err := lapsesAt(lease)
	if err != nil {
		return err
	}
	return m.cordoned.Update(keyOf(f), at, ebpf.UpdateAny)
}

func (c Cordoner) Uncordon(_ context.Context, f gpu.DeviceFile) error {
	unlock, err := c.lock(false)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer unlock()
	m, err := c.pinned()
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer m.Close()
	if err := m.cordoned.Delete(keyOf(f)); err != nil && !errors.Is(err, ebpf.ErrKeyNotExist) {
		return err
	}
	return c.unloadIfUnused(m)
}

func (c Cordoner) Cordoned(_ context.Context, f gpu.DeviceFile) (bool, error) {
	m, err := ebpf.LoadPinnedMap(c.pinPath("cordoned"), nil)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer m.Close()
	var at uint64
	err = m.Lookup(keyOf(f), &at)
	if errors.Is(err, ebpf.ErrKeyNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	now, err := bootNanos()
	return !lapsed(at, now), err
}

// Exempt moves the calling process into a new cgroup under Cgroup whose id the
// program lets through. Its children inherit the cgroup. Release moves the
// process back and removes the cgroup. It needs cgroup v2 at DefaultCgroup.
func (c Cordoner) Exempt(_ context.Context) (func() error, error) {
	unlock, err := c.lock(true)
	if err != nil {
		return nil, err
	}
	defer unlock()
	home, err := ownCgroup()
	if err != nil {
		return nil, err
	}
	dir := filepath.Join(c.cgroup(), exemptPrefix+strconv.Itoa(os.Getpid()))
	if err := os.Mkdir(dir, 0o750); err != nil && !errors.Is(err, os.ErrExist) {
		return nil, err
	}
	var st unix.Stat_t
	if err := unix.Stat(dir, &st); err != nil {
		return nil, errors.Join(err, os.Remove(dir))
	}
	undo := func() error { return c.unexempt(home, dir, st.Ino) }
	release := func() error {
		unlock, err := c.lock(false)
		if err != nil {
			return errors.Join(err, moveTo(home), os.Remove(dir))
		}
		defer unlock()
		return undo()
	}

	m, err := c.load()
	if err != nil {
		return nil, errors.Join(err, os.Remove(dir))
	}
	defer m.Close()
	if err := m.exempt.Update(st.Ino, uint64(0), ebpf.UpdateAny); err != nil {
		return nil, errors.Join(fmt.Errorf("exempt cgroup %s: %w", dir, err), undo())
	}
	if err := moveTo(dir); err != nil {
		return nil, errors.Join(err, undo())
	}
	return release, nil
}

func (c Cordoner) unexempt(home, dir string, id uint64) error {
	err := errors.Join(moveTo(home), os.Remove(dir))
	m, perr := c.pinned()
	if errors.Is(perr, os.ErrNotExist) {
		return err
	}
	if perr != nil {
		return errors.Join(err, perr)
	}
	defer m.Close()
	if derr := m.exempt.Delete(id); derr != nil && !errors.Is(derr, ebpf.ErrKeyNotExist) {
		err = errors.Join(err, derr)
	}
	return errors.Join(err, c.unloadIfUnused(m))
}

// ExemptHolders lets every process in the cgroups the holders run in open
// cordoned devices until release. The exemption is leased and renewed until
// release, so it lapses once this process dies. Holders in the root cgroup,
// which would exempt every process in it, and holders that exited are skipped.
func (c Cordoner) ExemptHolders(ctx context.Context, holders []gpu.Holder, lease time.Duration) (func() error, error) {
	if lease <= 0 {
		return nil, errors.New("exempting a holder needs a lease above zero")
	}
	ids, err := holderCgroups(holders)
	if err != nil || len(ids) == 0 {
		return func() error { return nil }, err
	}
	if err := c.setExempt(ids, lease); err != nil {
		return nil, errors.Join(err, c.dropExempt(ids))
	}
	renewCtx, stop := context.WithCancel(context.WithoutCancel(ctx))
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
			if err := c.setExempt(ids, lease); err != nil {
				renewErr = fmt.Errorf("renew the exemption: %w", err)
			}
		}
	})
	return func() error {
		stop()
		wg.Wait()
		return errors.Join(renewErr, c.dropExempt(ids))
	}, nil
}

func holderCgroups(holders []gpu.Holder) ([]uint64, error) {
	var ids []uint64
	for _, h := range holders {
		if h.PID <= 0 {
			continue
		}
		dir, err := cgroupOf(strconv.Itoa(h.PID))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("pid %d: %w", h.PID, err)
		}
		if dir == DefaultCgroup {
			continue
		}
		var st unix.Stat_t
		if err := unix.Stat(dir, &st); errors.Is(err, os.ErrNotExist) {
			continue
		} else if err != nil {
			return nil, err
		}
		if !slices.Contains(ids, st.Ino) {
			ids = append(ids, st.Ino)
		}
	}
	return ids, nil
}

func (c Cordoner) setExempt(ids []uint64, lease time.Duration) error {
	unlock, err := c.lock(true)
	if err != nil {
		return err
	}
	defer unlock()
	m, err := c.load()
	if err != nil {
		return err
	}
	defer m.Close()
	at, err := lapsesAt(lease)
	if err != nil {
		return err
	}
	for _, id := range ids {
		if err := m.exempt.Update(id, at, ebpf.UpdateAny); err != nil {
			return fmt.Errorf("exempt cgroup %d: %w", id, err)
		}
	}
	return nil
}

func (c Cordoner) dropExempt(ids []uint64) error {
	unlock, err := c.lock(false)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer unlock()
	m, err := c.pinned()
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer m.Close()
	var errs []error
	for _, id := range ids {
		if err := m.exempt.Delete(id); err != nil && !errors.Is(err, ebpf.ErrKeyNotExist) {
			errs = append(errs, err)
		}
	}
	return errors.Join(append(errs, c.unloadIfUnused(m))...)
}

// ownCgroup is the cgroup v2 directory of the calling process.
func ownCgroup() (string, error) { return cgroupOf("self") }

// cgroupOf is the cgroup v2 directory of process pid, under DefaultCgroup.
func cgroupOf(pid string) (string, error) {
	path := "/proc/" + pid + "/cgroup"
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	scan := bufio.NewScanner(f)
	for scan.Scan() {
		if dir, ok := strings.CutPrefix(scan.Text(), "0::"); ok {
			return filepath.Join(DefaultCgroup, dir), nil
		}
	}
	return "", errors.Join(scan.Err(), fmt.Errorf("no cgroup v2 entry in %s", path))
}

// moveTo moves every thread of the calling process into the cgroup at dir.
func moveTo(dir string) error {
	return os.WriteFile(filepath.Join(dir, "cgroup.procs"), []byte(strconv.Itoa(os.Getpid())), 0o600)
}

// lock takes an flock on the pin directory, so two processes never load,
// change and unload the pinned program at the same time.
func (c Cordoner) lock(create bool) (func(), error) {
	if create {
		if err := os.MkdirAll(c.pinDir(), 0o700); err != nil {
			return nil, err
		}
	}
	dir, err := os.Open(c.pinDir())
	if err != nil {
		return nil, err
	}
	for {
		err = unix.Flock(int(dir.Fd()), unix.LOCK_EX)
		if !errors.Is(err, unix.EINTR) {
			break
		}
	}
	if err != nil {
		return nil, errors.Join(fmt.Errorf("lock %s: %w", c.pinDir(), err), dir.Close())
	}
	return func() { _ = dir.Close() }, nil
}

func (c Cordoner) pinDir() string {
	if c.PinDir == "" {
		return DefaultPinDir
	}
	return c.PinDir
}

func (c Cordoner) cgroup() string {
	if c.Cgroup == "" {
		return DefaultCgroup
	}
	return c.Cgroup
}

func (c Cordoner) pinPath(name string) string { return filepath.Join(c.pinDir(), name) }

func (c Cordoner) pinned() (maps, error) {
	cordoned, err := ebpf.LoadPinnedMap(c.pinPath("cordoned"), nil)
	if err != nil {
		return maps{}, err
	}
	exempt, err := ebpf.LoadPinnedMap(c.pinPath("exempt"), nil)
	if err != nil {
		return maps{}, errors.Join(err, cordoned.Close())
	}
	m := maps{cordoned: cordoned, exempt: exempt}
	if exempt.ValueSize() != 8 {
		return maps{}, errors.Join(fmt.Errorf("the cordon at %s is an older gpuzap's: uncordon every GPU with it, or reboot", c.pinDir()), m.Close())
	}
	return m, nil
}

func (c Cordoner) load() (maps, error) {
	m, err := c.pinned()
	if err == nil || !errors.Is(err, os.ErrNotExist) {
		return m, err
	}
	var objs cordonObjects
	if err := loadCordonObjects(&objs, nil); err != nil {
		return maps{}, fmt.Errorf("load cordon program (needs Linux 6.6 or later): %w", err)
	}
	defer objs.Cordon.Close()
	m = maps{cordoned: objs.Cordoned, exempt: objs.Exempt}
	if err := c.attach(objs.Cordon, m); err != nil {
		return maps{}, errors.Join(err, m.Close())
	}
	return m, nil
}

func (c Cordoner) attach(prog *ebpf.Program, m maps) error {
	// A link left by a run that died while unloading would keep stale maps live.
	if err := c.unpin("link", "exempt"); err != nil {
		return err
	}
	l, err := link.AttachCgroup(link.CgroupOptions{
		Path:    c.cgroup(),
		Attach:  ebpf.AttachCGroupDevice,
		Program: prog,
	})
	if err != nil {
		return fmt.Errorf("attach cordon program to %s: %w", c.cgroup(), err)
	}
	defer l.Close()
	if err := l.Pin(c.pinPath("link")); err != nil {
		return fmt.Errorf("pin cordon link: %w", err)
	}
	if err := m.exempt.Pin(c.pinPath("exempt")); err != nil {
		return errors.Join(fmt.Errorf("pin exempt map: %w", err), l.Unpin())
	}
	if err := m.cordoned.Pin(c.pinPath("cordoned")); err != nil {
		return errors.Join(fmt.Errorf("pin cordon map: %w", err), m.exempt.Unpin(), l.Unpin())
	}
	return nil
}

// unloadIfUnused detaches the program once nothing is cordoned or exempt.
func (c Cordoner) unloadIfUnused(m maps) error {
	if err := errors.Join(c.prune(m), dropLapsed(m.cordoned)); err != nil {
		return err
	}
	if !empty[cordonDevice, uint64](m.cordoned) || !empty[uint64, uint64](m.exempt) {
		return nil
	}
	return c.unpin("cordoned", "exempt", "link")
}

// prune drops the exemptions of runs that died while exempt. Under the pin
// lock a live exempt run is inside its cgroup, so an empty one is stale. A
// leased exemption of a holder's cgroup stays until its lease lapses.
func (c Cordoner) prune(m maps) error {
	dirs, err := filepath.Glob(filepath.Join(c.cgroup(), exemptPrefix+"*"))
	if err != nil {
		return err
	}
	live := map[uint64]bool{}
	var errs []error
	for _, dir := range dirs {
		var st unix.Stat_t
		if err := unix.Stat(dir, &st); err != nil {
			errs = append(errs, err)
			continue
		}
		populated, err := populated(dir)
		switch {
		case err != nil:
			errs = append(errs, err)
			live[st.Ino] = true
		case populated:
			live[st.Ino] = true
		default:
			if err := os.Remove(dir); err != nil && !errors.Is(err, os.ErrNotExist) {
				errs = append(errs, err)
			}
		}
	}
	now, err := bootNanos()
	if err != nil {
		return errors.Join(append(errs, err)...)
	}
	var (
		id, at uint64
		stale  []uint64
	)
	for iter := m.exempt.Iterate(); iter.Next(&id, &at); {
		if at == 0 && !live[id] || lapsed(at, now) {
			stale = append(stale, id)
		}
	}
	for _, id := range stale {
		if err := m.exempt.Delete(id); err != nil && !errors.Is(err, ebpf.ErrKeyNotExist) {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func dropLapsed(cordoned *ebpf.Map) error {
	now, err := bootNanos()
	if err != nil {
		return err
	}
	var (
		dev   cordonDevice
		at    uint64
		stale []cordonDevice
	)
	for iter := cordoned.Iterate(); iter.Next(&dev, &at); {
		if lapsed(at, now) {
			stale = append(stale, dev)
		}
	}
	var errs []error
	for _, dev := range stale {
		if err := cordoned.Delete(dev); err != nil && !errors.Is(err, ebpf.ErrKeyNotExist) {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// populated reports whether any process is in the cgroup at dir or below it.
func populated(dir string) (bool, error) {
	events, err := os.ReadFile(filepath.Join(dir, "cgroup.events"))
	if err != nil {
		return false, err
	}
	for line := range strings.SplitSeq(string(events), "\n") {
		if v, ok := strings.CutPrefix(line, "populated "); ok {
			return v != "0", nil
		}
	}
	return false, fmt.Errorf("no populated line in %s/cgroup.events", dir)
}

// unpin removes pins in order; the program goes when its link pin does.
func (c Cordoner) unpin(names ...string) error {
	var err error
	for _, name := range names {
		if rerr := os.Remove(c.pinPath(name)); rerr != nil && !errors.Is(rerr, os.ErrNotExist) {
			err = errors.Join(err, rerr)
		}
	}
	return err
}

func empty[K, V any](m *ebpf.Map) bool {
	var (
		k K
		v V
	)
	return !m.Iterate().Next(&k, &v)
}
