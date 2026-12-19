//go:build emulator

package cli_test

import (
	"bytes"
	"cmp"
	"encoding/json"
	"io"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/sugarraysam/gpuzap/internal/cli"
	"github.com/sugarraysam/gpuzap/internal/fakehost"
)

type step struct {
	args    string
	want    []string
	wantNot []string
	wantErr string
	// wantCode is the exit code of a step that fails; zero means ErrorGeneric.
	wantCode cli.Code
}

func TestScenario(t *testing.T) {
	run(t, []step{
		{args: "get gpus", wantErr: "emulator not initialized"},
		{args: "emulator init --gpus 4", want: []string{"emulating 4 x h100"}},
		{args: "get host", want: []string{"KERNEL   6.12.94\n", "DRIVER   nvidia 580.159.03\n", "nvidia-drm's hold is reset-aware   595.44.02   false "}},
		{args: "emulator init --gpus 4 --driver 595.44.02 --kernel 6.18.2-1-generic", want: []string{"emulating 4 x h100"}},
		{args: "get host", want: []string{"KERNEL   6.18.2-1-generic\n", "DRIVER   nvidia 595.44.02\n", "reset-aware   595.44.02   true "}},
		{args: "emulator init --gpus 4 --driver latest", wantErr: `"latest": no version number`},
		{args: "emulator init --gpus 4", want: []string{"emulating 4 x h100"}},
		{args: "get gpus", want: []string{"gpu3   Ready    H100 SXM5 80GB   0000:04:00.0   0000:04:00.0"}},
		{args: "emulator hold gpu2 --container 4f1c2a9e8d7b6c5a", want: []string{"pid 1002 holds gpu2"}},
		{args: "get holders gpu2", want: []string{
			"gpu2   1000   nvidia-persistenced   nvidia-persistenced.service   -              -     keep",
			"gpu2   1002   python                -                             4f1c2a9e8d7b   -     block",
		}},
		{args: "drain gpu2", wantErr: "cannot drain: gpu2 held by pid 1002 (python) in container 4f1c2a9e8d7b", wantCode: cli.ErrorRefused},
		{args: "get gpus", want: []string{"gpu2   Ready,Cordoned"}},
		{args: "emulator hold gpu2", wantErr: "busy"},
		{args: "emulator release 1002", want: []string{"pid 1002 released"}},
		{args: "drain gpu2", want: []string{`msg="already cordoned" gpu=gpu2`, `msg="evicting unit" unit=nvidia-dcgm.service`, "msg=drained gpu=gpu2"}},
		{args: "uncordon gpu2", want: []string{"msg=uncordoned gpu=gpu2"}},
		{args: "reset 0000:02:00.0", wantErr: "gpu1 is not cordoned", wantCode: cli.ErrorRefused},
		{args: "drain gpu1", want: []string{"msg=cordoned gpu=gpu1", "msg=drained gpu=gpu1"}},
		{args: "reset 0000:02:00.0", want: []string{"msg=reset gpus=[gpu1]", "msg=took total=", " phases.lock=", " phases.reset=", " phases.health="}},
		{args: "get gpus", want: []string{"gpu1   Ready,Cordoned"}},
		{args: "get holders gpu1", wantNot: []string{"nvidia-persistenced"}},
		{args: "uncordon gpu1", want: []string{"msg=uncordoned gpu=gpu1", `msg="asking the vendor's daemons to open the GPU again" gpu=gpu1 daemons=[nvidia-persistenced.service]`}},
		{args: "get holders gpu1", want: []string{"gpu1   1000   nvidia-persistenced"}},
		{args: "emulator fault gpu0 --broken", want: []string{"gpu0 faulted"}},
		{args: "drain gpu0"},
		{args: "reset gpu0", want: []string{" phases.health=", " failed=health"}, wantErr: "gpu0 unhealthy after reset: emulated fault", wantCode: cli.ErrorReset},
		{args: "get gpus", want: []string{"gpu0   NotReady(emulated fault),Cordoned"}},
		{args: "reset gpu9", wantErr: `no GPU "gpu9"`, wantCode: cli.ErrorUsage},
		{args: "get pods", wantErr: `unknown resource "pods": want gpus, holders or host`},
		{args: "--vendor nvidia get gpus", wantErr: "no NVIDIA driver loaded"},
	})
}

func TestPodScenario(t *testing.T) {
	run(t, []step{
		{args: "emulator init --gpus 8", want: []string{"emulating 8 x h100"}},
		{args: "emulator hold gpu3 --pod ml/trainer-0/trainer --labels app=trainer", want: []string{"pid 1002 holds gpu3"}},
		{args: "emulator hold gpu5 --pod serving/inference-0/server --labels app=inference", want: []string{"pid 1003 holds gpu5"}},
		{args: "emulator hold gpu3 --pod ml/trainer-0", wantErr: "want NAMESPACE/NAME/CONTAINER"},
		{args: "get holders gpu3", want: []string{"ml/trainer-0/trainer   block"}},
		{args: "get holders gpu3 --evict-pods all", want: []string{"ml/trainer-0/trainer   evict"}},
		{args: "get holders gpu3 --evict-pods app=trainer", want: []string{"ml/trainer-0/trainer   evict"}},
		{args: "get holders gpu3 --evict-pods app=inference", want: []string{"ml/trainer-0/trainer   block"}},
		{args: "drain gpu3 --evict-pods app=inference", wantErr: "gpu3 held by pid 1002 (python) in pod ml/trainer-0 container trainer", wantCode: cli.ErrorRefused},
		{args: "drain gpu3 --evict-pods app=(", wantErr: "--evict-pods", wantCode: cli.ErrorUsage},
		{args: "get holders gpu3 --keep-pods app=(", wantErr: "--keep-pods", wantCode: cli.ErrorUsage},
		{args: "drain gpu3 --evict-pods --unload-modules", wantErr: `invalid argument "--unload-modules" for "--evict-pods" flag`, wantCode: cli.ErrorUsage},
		{args: "get holders gpu3 --keep-pods -v", wantErr: `invalid argument "-v" for "--keep-pods" flag`, wantCode: cli.ErrorUsage},
		{args: "uncordon gpu3", want: []string{"msg=uncordoned gpu=gpu3"}},
		{args: "drain gpu3", wantErr: "gpu3 held by pid 1002 (python) in pod ml/trainer-0 container trainer", wantCode: cli.ErrorRefused},
		{args: "uncordon gpu3"},
		{args: "drain gpu3 --evict-pods all --dry-run", want: []string{`msg="evicting pod" pod=ml/trainer-0 container=trainer dry_run=true`}},
		{args: "reset gpu3 --dry-run", wantErr: "gpu3 held by pid 1002 (python) in pod ml/trainer-0 container trainer: drain it first", wantCode: cli.ErrorRefused},
		{args: "drain gpu3 --evict-pods all --grace-period 1s", want: []string{
			`msg="evicting pod; the kubelet restarts it in place" pod=ml/trainer-0 container=trainer`,
			`msg="evicting unit" unit=nvidia-dcgm.service`, "msg=drained gpu=gpu3",
		}},
		{args: "reset gpu3", want: []string{"msg=reset gpus=[gpu3]"}},
		{args: "uncordon gpu3", want: []string{"msg=uncordoned gpu=gpu3"}},
		{args: "get holders", want: []string{"gpu3   1004   python", "ml/trainer-0/trainer", "gpu5   1003   python"}},
	})
}

func TestResetDrainScenario(t *testing.T) {
	run(t, []step{
		{args: "emulator init --gpus 4", want: []string{"emulating 4 x h100"}},
		{args: "emulator hold gpu2 --pod ml/trainer-0/trainer", want: []string{"pid 1002 holds gpu2"}},
		{args: "reset gpu2 --evict-pods all", wantErr: "--evict-pods needs --drain", wantCode: cli.ErrorUsage},
		{args: "reset gpu2 --drain", wantErr: "cannot drain: gpu2 held by pid 1002 (python) in pod ml/trainer-0 container trainer", wantCode: cli.ErrorRefused},
		{args: "get gpus", want: []string{"gpu2   Ready    "}},
		{args: "reset gpu2 --drain --evict-pods all --dry-run", want: []string{`pod=ml/trainer-0 container=trainer dry_run=true`, `msg="would reset" gpus=[gpu2] dry_run=true`}},
		{args: "get gpus", want: []string{"gpu2   Ready    "}},
		{args: "reset gpu2 --drain --evict-pods all", want: []string{
			"msg=cordoned gpu=gpu2", "msg=drained gpu=gpu2", "msg=reset gpus=[gpu2]", "msg=uncordoned gpu=gpu2",
			" phases.lock=", " phases.cordon=", " phases.drain=", " phases.reset=", " phases.health=", " phases.uncordon=",
		}},
		{args: "get gpus", want: []string{"gpu2   Ready    "}},
		{args: "emulator fault gpu1 --broken", want: []string{"gpu1 faulted"}},
		{args: "reset gpu1 --drain", wantErr: "gpu1 unhealthy after reset: emulated fault", wantCode: cli.ErrorReset},
		{args: "get gpus", want: []string{"gpu1   NotReady(emulated fault),Cordoned"}},
	})
}

func TestResetAfterReset(t *testing.T) {
	tests := []struct {
		name         string
		after        []string
		wantErr      string
		wantCode     cli.Code
		wantOut      []string
		wantCordoned bool
	}{
		{
			name:    "gets the GPUs, then the GPU reopens",
			after:   []string{"--after-reset", `echo "$GPUZAP_GPUS|$GPUZAP_UUIDS|$GPUZAP_PCI_ADDRESSES"`},
			wantOut: []string{`msg="ran the after-reset command"`, "output=gpu1|GPU-2d72d83a-c8c8-0fa5-6921-dc0421b95c56|0000:02:00.0\n", "phases.after_reset="},
		},
		{
			name:         "a failed command leaves the GPU cordoned",
			after:        []string{"--after-reset", "echo no record; exit 9"},
			wantErr:      "--after-reset: exit status 9: no record",
			wantCode:     cli.ErrorAfterReset,
			wantCordoned: true,
		},
		{
			name:         "a command that runs too long is stopped",
			after:        []string{"--after-reset", "sleep 5", "--after-reset-timeout", "100ms"},
			wantErr:      "--after-reset: timed out after 100ms",
			wantCode:     cli.ErrorAfterReset,
			wantCordoned: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			state := filepath.Join(t.TempDir(), "emulator.json")
			gpuzap := func(args ...string) (string, error) {
				var out bytes.Buffer
				cmd := cli.New("test")
				cmd.SetOut(&out)
				cmd.SetErr(&out)
				cmd.SetArgs(append([]string{"--vendor", "fakehost", "--emulator-state", state}, args...))
				err := cmd.ExecuteContext(t.Context())
				return out.String(), err
			}
			_, err := gpuzap("emulator", "init", "--gpus", "2")
			require.NoError(t, err)

			out, err := gpuzap(append([]string{"reset", "gpu1", "--drain"}, tt.after...)...)
			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
			} else {
				require.NoError(t, err)
			}
			require.Equal(t, tt.wantCode, cli.ExitCode(err))
			for _, want := range tt.wantOut {
				require.Contains(t, out, want)
			}
			gpus, err := gpuzap("get", "gpus")
			require.NoError(t, err)
			require.Equal(t, tt.wantCordoned, strings.Contains(gpus, "Cordoned"), gpus)
		})
	}
}

func TestDriverContainerScenario(t *testing.T) {
	const driver = "--pod gpu-operator/nvidia-driver-daemonset-x/nvidia-driver"
	run(t, []step{
		{args: "emulator init --gpus 8", want: []string{"emulating 8 x h100"}},
		{args: "emulator unit stop nvidia-persistenced.service"},
		{args: "emulator hold gpu3 gpu5 --command nvidia-persistenced " + driver, want: []string{"pid 1002 holds gpu3, gpu5"}},
		{args: "get holders gpu3", want: []string{"gpu-operator/nvidia-driver-daemonset-x/nvidia-driver   keep"}},
		{args: "drain gpu3", want: []string{`msg="evicting unit" unit=nvidia-dcgm.service`, "msg=drained gpu=gpu3"}},
		{args: "reset gpu3", want: []string{"msg=reset gpus=[gpu3]"}},
		{args: "get holders gpu3", wantNot: []string{"nvidia-persistenced"}},
		{args: "uncordon gpu3", want: []string{"msg=uncordoned gpu=gpu3", `msg="asking the vendor's daemons to open the GPU again" gpu=gpu3 daemons="[nvidia-persistenced.service nvidia-persistenced]"`}},
		{args: "get holders gpu3", want: []string{"gpu-operator/nvidia-driver-daemonset-x/nvidia-driver   keep"}},
		{args: "emulator hold gpu5 --command nvidia-smi " + driver, want: []string{"pid 1004 holds gpu5"}},
		{args: "drain gpu5 --evict-pods all", wantErr: "gpu5 held by pid 1004 (nvidia-smi) in pod gpu-operator/nvidia-driver-daemonset-x container nvidia-driver, which shares its container with nvidia-persistenced", wantCode: cli.ErrorRefused},
	})
}

func TestKernelModuleScenario(t *testing.T) {
	const note = "gpu1 held by kernel module nvidia_drm (nvidia-drm's hold is reset-aware since 595.44.02; this host runs 580.159.03; drain with --unload-modules to unload it)"
	run(t, []step{
		{args: "emulator init --gpus 4", want: []string{"emulating 4 x h100"}},
		{args: "emulator module load nvidia_drm modeset=Y", want: []string{"nvidia_drm loaded"}},
		{args: "get holders gpu1", want: []string{"gpu1   -      [nvidia_drm]", "block"}},
		{args: "get holders gpu1 --unload-modules", want: []string{"[nvidia_drm]", "evict"}},
		{args: "drain gpu1", wantErr: note, wantCode: cli.ErrorRefused},
		{args: "reset gpu1 --dry-run", wantErr: "gpu1 held by kernel module nvidia_drm", wantCode: cli.ErrorRefused},
		{args: "drain gpu1 --unload-modules --dry-run", want: []string{`msg="unloading kernel module" module=nvidia_drm dry_run=true`}},
		{args: "drain gpu1 --unload-modules", want: []string{`msg="unloading kernel module" module=nvidia_drm` + "\n", "msg=drained gpu=gpu1"}},
		{args: "get holders gpu1", wantNot: []string{"nvidia_drm"}},
		{args: "reset gpu1", want: []string{"msg=reset gpus=[gpu1]"}},
		{args: "uncordon gpu1", want: []string{"msg=uncordoned gpu=gpu1"}},
		{args: "get holders gpu1", want: []string{"[nvidia_drm]"}},
		{args: "emulator init --gpus 4 --driver 595.44.02", want: []string{"emulating 4 x h100"}},
		{args: "emulator module load nvidia_drm modeset=Y", want: []string{"nvidia_drm loaded"}},
		{args: "get holders gpu1", wantNot: []string{"nvidia_drm"}},
		{args: "drain gpu1", want: []string{"msg=drained gpu=gpu1"}},
		{args: "reset gpu1", want: []string{"msg=reset gpus=[gpu1]"}, wantNot: []string{"unloading"}},
		{args: "emulator init --gpus 4", want: []string{"emulating 4 x h100"}},
		{args: "emulator module load nvidia_drm modeset=N", want: []string{"nvidia_drm loaded"}},
		{args: "drain gpu1", want: []string{"msg=drained gpu=gpu1"}},
		{args: "reset gpu1", want: []string{"msg=reset gpus=[gpu1]"}},
	})
}

func TestUncordonScenario(t *testing.T) {
	run(t, []step{
		{args: "emulator init --gpus 4", want: []string{"emulating 4 x h100"}},
		{args: "emulator hold gpu0 gpu1 --pod ml/trainer-0/trainer --skips-cordoned", want: []string{"pid 1002 holds gpu0, gpu1"}},
		{args: "drain gpu1 gpu2 --evict-pods all", want: []string{"pod=ml/trainer-0 container=trainer", `msg="evicting unit" unit=nvidia-dcgm.service`}},
		{args: "uncordon gpu1", want: []string{"msg=uncordoned gpu=gpu1"}, wantNot: []string{"restarting"}},
		{args: "get holders gpu1", wantNot: []string{"trainer", "nv-hostengine"}},
		{args: "uncordon gpu2", want: []string{"msg=uncordoned gpu=gpu2", `msg="restarting pod so it opens every GPU" pod=ml/trainer-0 container=trainer`}},
		{args: "get holders gpu1", want: []string{"ml/trainer-0/trainer", "nv-hostengine"}},
		{args: "get holders gpu2", want: []string{"nv-hostengine"}},
		{args: "uncordon all", wantNot: []string{"restarting"}},
		{args: "cordon gpu2", want: []string{"msg=cordoned gpu=gpu2"}},
		{args: "emulator stop nvidia-persistenced.service", want: []string{"stopped"}},
		{args: "emulator start nvidia-persistenced.service", want: []string{"started"}},
		{args: "get holders gpu3", want: []string{"nvidia-persistenced"}},
		{args: "get holders gpu2", wantNot: []string{"nvidia-persistenced"}},
		{args: "uncordon gpu2", want: []string{"msg=uncordoned gpu=gpu2", `msg="asking the vendor's daemons to open the GPU again" gpu=gpu2 daemons=[nvidia-persistenced.service]`}, wantNot: []string{"level=WARN"}},
		{args: "get holders gpu2", want: []string{"nvidia-persistenced"}},
		{args: "uncordon gpu2", wantNot: []string{"asking"}},
	})
}

func run(t *testing.T, steps []step) {
	t.Helper()
	state := filepath.Join(t.TempDir(), "emulator.json")
	for _, step := range steps {
		var out bytes.Buffer
		cmd := cli.New("test")
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		cmd.SetArgs(append([]string{"--vendor", "fakehost", "--emulator-state", state}, strings.Fields(step.args)...))
		err := cmd.ExecuteContext(t.Context())
		if step.wantErr != "" {
			require.ErrorContains(t, err, step.wantErr, step.args)
			require.Equal(t, cmp.Or(step.wantCode, cli.ErrorGeneric), cli.ExitCode(err), step.args)
		} else {
			require.NoError(t, err, step.args)
		}
		for _, want := range step.want {
			require.Contains(t, out.String(), want, step.args)
		}
		for _, not := range step.wantNot {
			require.NotContains(t, out.String(), not, step.args)
		}
	}
}

func TestLockTimeoutExits7(t *testing.T) {
	state := filepath.Join(t.TempDir(), "emulator.json")
	gpuzap := func(args string) error {
		cmd := cli.New("test")
		cmd.SetOut(io.Discard)
		cmd.SetErr(io.Discard)
		cmd.SetArgs(append([]string{"--vendor", "fakehost", "--emulator-state", state}, strings.Fields(args)...))
		return cmd.ExecuteContext(t.Context())
	}
	require.NoError(t, gpuzap("emulator init --gpus 2"))
	unlock, err := fakehost.New(state).Lock(t.Context())
	require.NoError(t, err)
	defer func() { require.NoError(t, unlock()) }()

	tests := []struct {
		args     string
		wantCode cli.Code
	}{
		{args: "cordon gpu0 --lock-timeout 50ms", wantCode: cli.ErrorLocked},
		{args: "drain gpu0 --lock-timeout 50ms", wantCode: cli.ErrorLocked},
		{args: "reset gpu0 --lock-timeout 50ms", wantCode: cli.ErrorLocked},
		{args: "uncordon gpu0 --lock-timeout 50ms", wantCode: cli.ErrorLocked},
		{args: "drain gpu0 --dry-run --lock-timeout 50ms", wantCode: cli.OK},
	}
	for _, tt := range tests {
		t.Run(tt.args, func(t *testing.T) {
			require.Equal(t, tt.wantCode, cli.ExitCode(gpuzap(tt.args)))
		})
	}
}

func TestLogLevelAndStreams(t *testing.T) {
	state := filepath.Join(t.TempDir(), "emulator.json")
	gpuzap := func(args string) (stdout, stderr string, err error) {
		var o, e bytes.Buffer
		cmd := cli.New("test")
		cmd.SetOut(&o)
		cmd.SetErr(&e)
		cmd.SetArgs(append([]string{"--vendor", "fakehost", "--emulator-state", state}, strings.Fields(args)...))
		err = cmd.ExecuteContext(t.Context())
		return o.String(), e.String(), err
	}
	_, _, err := gpuzap("emulator init --gpus 2")
	require.NoError(t, err)

	tests := []struct {
		args, wantOut, wantErr, wantNotErr string
		fails                              bool
	}{
		{args: "cordon gpu0", wantErr: "level=INFO msg=cordoned gpu=gpu0"},
		{args: "uncordon gpu0 --log-level warn", wantNotErr: "msg=uncordoned"},
		{args: "drain gpu1 --log-level debug", wantErr: "level=DEBUG msg=\"phase ended\" phase=lock"},
		{args: "get gpus --log-level error", wantOut: "gpu1   Ready,Cordoned"},
		{args: "get gpus --log-level loud", wantErr: `invalid argument "loud" for "--log-level"`, fails: true},
	}
	for _, tt := range tests {
		t.Run(tt.args, func(t *testing.T) {
			stdout, stderr, err := gpuzap(tt.args)
			if tt.fails {
				require.ErrorContains(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			require.Contains(t, stdout, tt.wantOut)
			require.Contains(t, stderr, tt.wantErr)
			if tt.wantNotErr != "" {
				require.NotContains(t, stderr, tt.wantNotErr)
			}
			require.NotContains(t, stdout, "level=", "logs stay off stdout")
		})
	}
}

func TestJSON(t *testing.T) {
	state := filepath.Join(t.TempDir(), "emulator.json")
	gpuzap := func(args string) (stdout, stderr string, err error) {
		var o, e bytes.Buffer
		cmd := cli.New("test")
		cmd.SetOut(&o)
		cmd.SetErr(&e)
		cmd.SetArgs(append([]string{"--vendor", "fakehost", "--emulator-state", state}, strings.Fields(args)...))
		err = cli.Execute(t.Context(), cmd)
		return o.String(), e.String(), err
	}
	for _, args := range []string{
		"emulator init --gpus 2",
		"emulator hold gpu1 --pod ml/trainer-0/trainer --labels app=trainer --container 4f1c2a9e8d7b6c5a",
		"emulator module load nvidia_drm modeset=Y",
	} {
		_, _, err := gpuzap(args)
		require.NoError(t, err, args)
	}

	tests := []struct {
		args    string
		into    any
		want    any
		wantLog []map[string]any
		wantErr string
	}{
		{
			args:    "cordon gpu0 --json",
			wantLog: []map[string]any{{"level": "INFO", "msg": "cordoned", "gpu": "gpu0"}},
		},
		{
			args: "get gpus --json",
			into: &[]map[string]any{},
			want: &[]map[string]any{
				{"name": "gpu0", "uuid": "GPU-d64dbec7-9f79-444f-4a37-177ddb37b314", "model": "H100 SXM5 80GB", "pci_address": "0000:01:00.0", "reset_group": "0000:01:00.0", "device": "/dev/nvidia0", "ready": true, "cordoned": true},
				{"name": "gpu1", "uuid": "GPU-2d72d83a-c8c8-0fa5-6921-dc0421b95c56", "model": "H100 SXM5 80GB", "pci_address": "0000:02:00.0", "reset_group": "0000:02:00.0", "device": "/dev/nvidia1", "ready": true, "cordoned": false},
			},
		},
		{
			args: "get holders gpu1 --json --evict-pods app=trainer",
			into: &[]map[string]any{},
			want: &[]map[string]any{
				{"gpu": "gpu1", "pid": float64(1000), "command": "nvidia-persistenced", "unit": "nvidia-persistenced.service", "on_drain": "keep"},
				{"gpu": "gpu1", "pid": float64(1001), "command": "nv-hostengine", "unit": "nvidia-dcgm.service", "on_drain": "evict"},
				{
					"gpu": "gpu1", "pid": float64(1002), "command": "python", "container": "4f1c2a9e8d7b6c5a", "on_drain": "evict",
					"pod": map[string]any{"namespace": "ml", "name": "trainer-0", "uid": "uid-trainer-0", "container": "trainer", "labels": map[string]any{"app": "trainer"}},
				},
				{
					"gpu": "gpu1", "module": "nvidia_drm", "on_drain": "block",
					"note": "nvidia-drm's hold is reset-aware since 595.44.02; this host runs 580.159.03; drain with --unload-modules to unload it",
				},
			},
		},
		{
			args: "get host --json",
			into: &map[string]any{},
			want: &map[string]any{"kernel": "6.12.94", "driver": map[string]any{"name": "nvidia", "version": "580.159.03", "gates": []any{map[string]any{
				"name": "nvidia-drm's hold is reset-aware", "since": "595.44.02", "applies": false,
				"source": "https://github.com/NVIDIA/open-gpu-kernel-modules/blob/2c7bfb47060233bda7c37c8065c0ddcac0d3da05/src/nvidia-modeset/kapi/src/nvkms-kapi.c#L948",
			}}}},
		},
		{
			args:    "reset gpu7 --json",
			wantLog: []map[string]any{{"level": "INFO", "msg": "took"}, {"level": "ERROR", "msg": `no GPU "gpu7"`}},
			wantErr: `no GPU "gpu7"`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.args, func(t *testing.T) {
			stdout, stderr, err := gpuzap(tt.args)
			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
			} else {
				require.NoError(t, err)
			}
			if tt.into != nil {
				require.NoError(t, json.Unmarshal([]byte(stdout), tt.into), stdout)
				require.Equal(t, tt.want, tt.into)
			}
			var records []map[string]any
			for line := range strings.Lines(stderr) {
				var r map[string]any
				require.NoError(t, json.Unmarshal([]byte(line), &r), line)
				records = append(records, r)
			}
			require.Len(t, records, len(tt.wantLog), stderr)
			for i, want := range tt.wantLog {
				for k, v := range want {
					require.Equal(t, v, records[i][k], stderr)
				}
			}
		})
	}
}

func TestExecuteReportsTheError(t *testing.T) {
	var stderr bytes.Buffer
	cmd := cli.New("test")
	cmd.SetErr(&stderr)
	cmd.SetArgs([]string{"--vendor", "nope", "get", "gpus"})
	require.Error(t, cli.Execute(t.Context(), cmd))
	require.Equal(t, "Error: unknown vendor \"nope\": want auto, nvidia, amd, fakehost\n", stderr.String())
}
