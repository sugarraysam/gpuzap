package emulator_test

import (
	"errors"
	"path/filepath"
	"slices"
	"strconv"
	"testing"

	v1 "github.com/sugarraysam/gpuzap/api/v1"
	"github.com/sugarraysam/gpuzap/emulator"
	"github.com/sugarraysam/gpuzap/gpu"
)

func newEmulator(t *testing.T, profile string) (*emulator.Emulator, []v1.GPU) {
	t.Helper()
	e := emulator.New(filepath.Join(t.TempDir(), "state.json"))
	if err := e.Init(profile); err != nil {
		t.Fatalf("Init(%s): %v", profile, err)
	}
	gpus, err := e.GPUs(t.Context())
	if err != nil {
		t.Fatalf("GPUs: %v", err)
	}
	return e, gpus
}

func owners(hs []v1.Holder) []string {
	out := make([]string, len(hs))
	for i, h := range hs {
		out[i] = h.Owner()
	}
	return out
}

func TestDefaultHost(t *testing.T) {
	e, gpus := newEmulator(t, emulator.DefaultProfile)
	if len(gpus) != 8 {
		t.Fatalf("got %d GPUs, want 8", len(gpus))
	}
	holders, err := e.Holders(t.Context(), gpus[0].CharDevs)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"unit/nvidia-persistenced.service", "unit/nvidia-dcgm.service"}
	if got := owners(holders); !slices.Equal(got, want) {
		t.Errorf("holders of gpu/0 = %v, want %v", got, want)
	}
	shared, err := e.Holders(t.Context(), gpus[0].Shared)
	if err != nil {
		t.Fatal(err)
	}
	if len(shared) != 3 {
		t.Errorf("holders of shared devices = %v, want persistenced, dcgm and fabric manager", owners(shared))
	}
}

func TestDomains(t *testing.T) {
	tests := []struct {
		profile string
		want    []v1.Domain
		wantErr error
	}{
		{profile: "h100-hgx", want: []v1.Domain{{ID: "0000:2a:00.0", GPUs: []v1.BDF{"0000:2a:00.0"}}}},
		{profile: "a100-hgx", want: []v1.Domain{{ID: "baseboard", GPUs: []v1.BDF{
			"0000:18:00.0", "0000:2a:00.0", "0000:3a:00.0", "0000:5d:00.0",
			"0000:9a:00.0", "0000:ab:00.0", "0000:ba:00.0", "0000:db:00.0",
		}}}},
		{profile: "gb200-nvl", wantErr: gpu.ErrDomainUnsupported},
	}
	for _, tt := range tests {
		t.Run(tt.profile, func(t *testing.T) {
			e, gpus := newEmulator(t, tt.profile)
			got, err := e.Domains(t.Context(), gpus[1:2])
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("Domains error = %v, want %v", err, tt.wantErr)
			}
			if len(got) != len(tt.want) {
				t.Fatalf("Domains = %+v, want %+v", got, tt.want)
			}
			for i := range got {
				if got[i].ID != tt.want[i].ID || !slices.Equal(got[i].GPUs, tt.want[i].GPUs) || got[i].Reason == "" {
					t.Errorf("domain %d = %+v, want %+v with a reason", i, got[i], tt.want[i])
				}
			}
		})
	}
}

func TestReset(t *testing.T) {
	tests := []struct {
		name        string
		setup       func(t *testing.T, e *emulator.Emulator, g v1.GPU)
		wantErr     bool
		wantResets  int
		wantFaults  int
		wantNewUUID bool
	}{
		{
			name:       "vendor daemons do not block",
			wantResets: 1,
		},
		{
			name: "workload blocks",
			setup: func(t *testing.T, e *emulator.Emulator, g v1.GPU) {
				t.Helper()
				hold(t, e, emulator.Hold{GPUs: []v1.BDF{g.BDF}, Comm: "python", Pod: &v1.PodRef{Namespace: "ml", Name: "llm-0"}})
			},
			wantErr: true,
		},
		{
			name: "kernel holder blocks",
			setup: func(t *testing.T, e *emulator.Emulator, g v1.GPU) {
				t.Helper()
				hold(t, e, emulator.Hold{GPUs: []v1.BDF{g.BDF}, Kernel: "nvidia_peermem"})
			},
			wantErr: true,
		},
		{
			name: "holder of shared devices only does not block",
			setup: func(t *testing.T, e *emulator.Emulator, _ v1.GPU) {
				t.Helper()
				hold(t, e, emulator.Hold{GPUs: []v1.BDF{"0000:db:00.0"}, Comm: "python", Shared: true})
			},
			wantResets: 1,
		},
		{
			name: "fault knob rejects reset",
			setup: func(t *testing.T, e *emulator.Emulator, g v1.GPU) {
				t.Helper()
				fault(t, e, g.BDF, "Xid 79", emulator.Knobs{ResetFails: true})
			},
			wantErr:    true,
			wantFaults: 1,
		},
		{
			name: "reset clears an Xid",
			setup: func(t *testing.T, e *emulator.Emulator, g v1.GPU) {
				t.Helper()
				fault(t, e, g.BDF, "Xid 79", emulator.Knobs{})
			},
			wantResets: 1,
		},
		{
			name: "sticky fault survives reset",
			setup: func(t *testing.T, e *emulator.Emulator, g v1.GPU) {
				t.Helper()
				fault(t, e, g.BDF, "Xid 79", emulator.Knobs{StickyFault: true})
			},
			wantResets: 1,
			wantFaults: 1,
		},
		{
			name: "uuid changes",
			setup: func(t *testing.T, e *emulator.Emulator, g v1.GPU) {
				t.Helper()
				fault(t, e, g.BDF, "", emulator.Knobs{NewUUIDOnReset: true})
			},
			wantResets:  1,
			wantNewUUID: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e, gpus := newEmulator(t, emulator.DefaultProfile)
			g := gpus[0]
			dcgm := v1.Holder{Unit: "nvidia-dcgm.service"}
			if err := e.Evict(t.Context(), dcgm, []v1.BDF{g.BDF}); err != nil {
				t.Fatal(err)
			}
			if tt.setup != nil {
				tt.setup(t, e, g)
			}

			err := e.Reset(t.Context(), v1.Domain{ID: g.Name(), GPUs: []v1.BDF{g.BDF}})
			if (err != nil) != tt.wantErr {
				t.Fatalf("Reset error = %v, wantErr %v", err, tt.wantErr)
			}

			resets, _ := e.Resets()
			if resets[g.BDF] != tt.wantResets {
				t.Errorf("resets = %d, want %d", resets[g.BDF], tt.wantResets)
			}
			after, _ := e.GPUs(t.Context())
			if len(after[0].Faults) != tt.wantFaults {
				t.Errorf("faults = %v, want %d", after[0].Faults, tt.wantFaults)
			}
			if (after[0].UUID != g.UUID) != tt.wantNewUUID {
				t.Errorf("uuid %s -> %s, wantNewUUID %v", g.UUID, after[0].UUID, tt.wantNewUUID)
			}
			settings, _ := e.Snapshot(t.Context(), g)
			if wiped := settings["persistence_mode"] == "Disabled"; wiped != (tt.wantResets > 0) {
				t.Errorf("settings after reset = %v, want wiped=%v", settings, tt.wantResets > 0)
			}
		})
	}
}

func TestCordonGatesOpens(t *testing.T) {
	e, gpus := newEmulator(t, emulator.DefaultProfile)
	g := gpus[2]
	ctx := t.Context()

	if err := e.Evict(ctx, v1.Holder{Unit: "nvidia-dcgm.service"}, []v1.BDF{g.BDF}); err != nil {
		t.Fatal(err)
	}
	if err := e.Cordon(ctx, g.BDF, "test"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Hold(emulator.Hold{GPUs: []v1.BDF{g.BDF}, Comm: "python"}); !errors.Is(err, gpu.ErrCordoned) {
		t.Errorf("Hold on a cordoned GPU error = %v, want ErrCordoned", err)
	}
	if _, err := e.Hold(emulator.Hold{GPUs: []v1.BDF{gpus[3].BDF}, Comm: "python"}); err != nil {
		t.Errorf("Hold on an uncordoned GPU: %v", err)
	}
	if restored, err := e.Restore(ctx, []v1.BDF{g.BDF}); !errors.Is(err, gpu.ErrCordoned) || len(restored) != 0 {
		t.Errorf("Restore while cordoned = %v, %v; want nothing restored and ErrCordoned", restored, err)
	}

	if err := e.Uncordon(ctx, g.BDF); err != nil {
		t.Fatal(err)
	}
	restored, err := e.Restore(ctx, []v1.BDF{g.BDF})
	if err != nil || len(restored) != 1 || restored[0].Unit != "nvidia-dcgm.service" {
		t.Fatalf("Restore after uncordon = %v, %v; want nvidia-dcgm.service", restored, err)
	}
	if left, _ := e.Evictions(ctx); len(left) != 0 {
		t.Errorf("evictions left after restore: %v", left)
	}
}

func TestRelease(t *testing.T) {
	e, gpus := newEmulator(t, emulator.DefaultProfile)
	bdf := []v1.BDF{gpus[0].BDF}
	pid := hold(t, e, emulator.Hold{GPUs: bdf, Comm: "sleep"})
	hold(t, e, emulator.Hold{GPUs: bdf, Kernel: "nvidia_peermem"})

	for _, who := range []string{"nvidia_peermem", strconv.Itoa(pid)} {
		if err := e.Release(who); err != nil {
			t.Errorf("Release(%s): %v", who, err)
		}
	}
	if err := e.Release("424242"); err == nil {
		t.Error("Release of an unknown pid succeeded")
	}
	holders, _ := e.Holders(t.Context(), gpus[0].CharDevs)
	if len(holders) != 2 {
		t.Errorf("holders after release = %v, want the two units", owners(holders))
	}
}

func hold(t *testing.T, e *emulator.Emulator, h emulator.Hold) int {
	t.Helper()
	pid, err := e.Hold(h)
	if err != nil {
		t.Fatalf("Hold(%+v): %v", h, err)
	}
	return pid
}

func fault(t *testing.T, e *emulator.Emulator, bdf v1.BDF, f string, k emulator.Knobs) {
	t.Helper()
	if err := e.Fault(bdf, f, k); err != nil {
		t.Fatal(err)
	}
}
