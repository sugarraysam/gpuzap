package holders

import (
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"sync"

	"github.com/cilium/ebpf"
	"github.com/cilium/ebpf/link"
	"github.com/prometheus/procfs"

	"github.com/sugarraysam/gpuzap/gpu"
)

// cache keeps loaded iterators. Calls share its wanted map, so they take turns.
type cache struct {
	mu   sync.Mutex
	objs *holdersObjects
}

func (f Finder) Holders(_ context.Context, files []gpu.DeviceFile) ([]gpu.Holder, error) {
	objs, done, err := f.iterators()
	if err != nil {
		return nil, err
	}
	defer done()
	byDev := make(map[uint32]gpu.DeviceFile, len(files))
	defer func() {
		for dev := range byDev {
			_ = objs.Wanted.Delete(dev)
		}
	}()
	for _, file := range files {
		dev := kernelDev(file)
		byDev[dev] = file
		if err := objs.Wanted.Put(dev, uint8(1)); err != nil {
			return nil, err
		}
	}
	var all []found
	for _, prog := range []*ebpf.Program{objs.TaskFile, objs.TaskVma} {
		records, err := iterate(prog)
		if err != nil {
			return nil, err
		}
		for _, r := range records {
			all = append(all, found{pid: int(r.Pid), file: byDev[r.Dev]})
		}
	}
	fs, err := procfs.NewDefaultFS()
	if err != nil {
		return nil, err
	}
	return describeAll(fs, all), nil
}

// iterators returns loaded iterators and the func to call when done with them.
func (f Finder) iterators() (*holdersObjects, func(), error) {
	if f.cache == nil {
		objs, err := load()
		if err != nil {
			return nil, nil, err
		}
		return objs, func() { _ = objs.Close() }, nil
	}
	f.cache.mu.Lock()
	if f.cache.objs == nil {
		objs, err := load()
		if err != nil {
			f.cache.mu.Unlock()
			return nil, nil, err
		}
		f.cache.objs = objs
	}
	return f.cache.objs, f.cache.mu.Unlock, nil
}

func (f Finder) Close() error {
	if f.cache == nil {
		return nil
	}
	f.cache.mu.Lock()
	defer f.cache.mu.Unlock()
	if f.cache.objs == nil {
		return nil
	}
	err := f.cache.objs.Close()
	f.cache.objs = nil
	return err
}

func load() (*holdersObjects, error) {
	var objs holdersObjects
	if err := loadHoldersObjects(&objs, nil); err != nil {
		return nil, fmt.Errorf("load holder iterators (needs Linux 6.6 or later with BTF): %w", err)
	}
	return &objs, nil
}

// kernelDev is the kernel's dev_t encoding (MKDEV), which i_rdev holds.
func kernelDev(f gpu.DeviceFile) uint32 { return f.Major<<20 | f.Minor }

func iterate(prog *ebpf.Program) ([]holdersRecord, error) {
	it, err := link.AttachIter(link.IterOptions{Program: prog})
	if err != nil {
		return nil, fmt.Errorf("attach %s: %w", prog, err)
	}
	defer it.Close()
	rd, err := it.Open()
	if err != nil {
		return nil, err
	}
	defer rd.Close()
	data, err := io.ReadAll(rd)
	if err != nil {
		return nil, err
	}
	const size = 8
	records := make([]holdersRecord, 0, len(data)/size)
	for b := data; len(b) >= size; b = b[size:] {
		records = append(records, holdersRecord{
			Pid: binary.NativeEndian.Uint32(b[0:]),
			Dev: binary.NativeEndian.Uint32(b[4:]),
		})
	}
	return records, nil
}
