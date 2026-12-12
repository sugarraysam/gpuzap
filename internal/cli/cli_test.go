package cli

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	v1 "github.com/sugarraysam/gpuzap/api/v1"
)

type step struct {
	args       string
	wantExit   int
	wantStdout []string
	wantStderr []string
}

func runSteps(t *testing.T, steps []step) {
	t.Helper()
	t.Setenv("GPUZAP_BACKEND", "emulator")
	t.Setenv("GPUZAP_EMULATOR_STATE", filepath.Join(t.TempDir(), "state.json"))
	for _, s := range steps {
		var stdout, stderr bytes.Buffer
		code := Execute("test", strings.Fields(s.args), &stdout, &stderr)
		if code != s.wantExit {
			t.Fatalf("gpuzap %s: exit %d, want %d\nstdout:\n%s\nstderr:\n%s", s.args, code, s.wantExit, stdout.String(), stderr.String())
		}
		for _, want := range s.wantStdout {
			if !strings.Contains(stdout.String(), want) {
				t.Errorf("gpuzap %s: stdout missing %q\n%s", s.args, want, stdout.String())
			}
		}
		for _, want := range s.wantStderr {
			if !strings.Contains(stderr.String(), want) {
				t.Errorf("gpuzap %s: stderr missing %q\n%s", s.args, want, stderr.String())
			}
		}
	}
}

func TestCommands(t *testing.T) {
	tests := []struct {
		name  string
		steps []step
	}{
		{
			name: "get lists eight ready GPUs",
			steps: []step{
				{args: "get gpus", wantStdout: []string{"NAME", "gpu/0", "gpu/7", "NVIDIA H100 80GB HBM3", "Ready"}},
				{args: "get 3 -o wide", wantStdout: []string{"UUID", "GPU-", "<none>"}},
			},
		},
		{
			name: "reset evicts dcgm and brings it back",
			steps: []step{
				{args: "reset gpu/3", wantStdout: []string{
					"gpu/3 cordoned",
					"unit/nvidia-dcgm.service evicted",
					"domain/0000:5d:00.0 reset",
					"gpu/3 verified, settings restored",
					"gpu/3 uncordoned",
					"unit/nvidia-dcgm.service restarted",
					"reset of gpu/3 succeeded",
				}},
			},
		},
		{
			name: "a workload refuses the reset and exits 1",
			steps: []step{
				{args: "emulator hold gpu/1 --pod ml/llm-0 --shared", wantStdout: []string{"holds gpu/1"}},
				{args: "holders 1", wantStdout: []string{"pod/ml/llm-0", "Block"}},
				{args: "reset gpu/1 --dry-run", wantStdout: []string{"would fail (dry run): WorkloadHoldsDevice"}},
				{args: "reset gpu/1", wantExit: 1, wantStderr: []string{"failed in Draining: WorkloadHoldsDevice", "pod/ml/llm-0"}},
				{args: "get 1", wantStdout: []string{"Ready ", "3 (1 blocking)"}},
			},
		},
		{
			name: "drain, cordon gate, uncordon",
			steps: []step{
				{args: "drain 2", wantStdout: []string{"gpu/2 cordoned", "gpu/2 drained"}},
				{args: "emulator hold 2 --process sleep", wantExit: 1, wantStderr: []string{"gpu is cordoned"}},
				{args: "describe gpu/2", wantStdout: []string{"Ready,Cordoned", "gpuzap drain", "unit/nvidia-dcgm.service since"}},
				{args: "uncordon 2", wantStdout: []string{"gpu/2 uncordoned", "unit/nvidia-dcgm.service restarted"}},
			},
		},
		{
			name: "driver rejection leaves the GPU cordoned",
			steps: []step{
				{args: "emulator fault 4 --xid 79 --reset-fails", wantStdout: []string{"gpu/4 faulted"}},
				{args: "get 4", wantStdout: []string{"Unhealthy"}},
				{args: "reset 4", wantExit: 1, wantStderr: []string{"ResetRejected"}},
				{args: "get 4", wantStdout: []string{"Unhealthy,Cordoned"}},
			},
		},
		{
			name: "a100 widens to the baseboard",
			steps: []step{
				{args: "emulator init --profile a100-hgx", wantStdout: []string{"a100-hgx with 8 GPUs"}},
				{args: "reset 5 --dry-run", wantStdout: []string{"domain/baseboard widened to 8 GPUs", "would succeed"}},
			},
		},
		{
			name: "usage errors exit 1",
			steps: []step{
				{args: "reset 9", wantExit: 1, wantStderr: []string{`gpu not found: "9"`}},
				{args: "get -o yaml", wantExit: 1, wantStderr: []string{"unknown output"}},
				{args: "get --backend nvidia", wantExit: 1, wantStderr: []string{"not implemented"}},
				{args: "emulator hold 1", wantExit: 1},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) { runSteps(t, tt.steps) })
	}
}

func TestJSONOutputExitsZeroOnRefusal(t *testing.T) {
	t.Setenv("GPUZAP_BACKEND", "emulator")
	t.Setenv("GPUZAP_EMULATOR_STATE", filepath.Join(t.TempDir(), "state.json"))
	var stdout, stderr bytes.Buffer
	if code := Execute("test", []string{"emulator", "hold", "0", "--kernel", "nvidia_peermem"}, &stdout, &stderr); code != 0 {
		t.Fatalf("hold: exit %d: %s", code, stderr.String())
	}
	stdout.Reset()

	if code := Execute("test", []string{"reset", "0", "-o", "json"}, &stdout, &stderr); code != 0 {
		t.Fatalf("reset -o json: exit %d, want 0: %s", code, stderr.String())
	}
	var rep v1.Report
	if err := json.Unmarshal(stdout.Bytes(), &rep); err != nil {
		t.Fatalf("stdout is not one JSON report: %v\n%s", err, stdout.String())
	}
	if rep.APIVersion != v1.APIVersion || rep.Kind != "Report" {
		t.Errorf("type meta = %s/%s", rep.APIVersion, rep.Kind)
	}
	if rep.Phase != v1.PhaseFailed || rep.Failure == nil || rep.Failure.Class != v1.FailureKernelHolder {
		t.Errorf("report = phase %s failure %+v, want Failed/KernelHolder", rep.Phase, rep.Failure)
	}
}
