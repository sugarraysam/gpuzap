// Package cli is the gpuzap command line, shaped after kubectl.
package cli

import (
	"cmp"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/spf13/cobra"

	"github.com/sugarraysam/gpuzap/drain"
	"github.com/sugarraysam/gpuzap/gpu"
	"github.com/sugarraysam/gpuzap/vendors/amd"
	"github.com/sugarraysam/gpuzap/vendors/fakenvidia"
	"github.com/sugarraysam/gpuzap/vendors/nvidia"
)

type options struct {
	vendor        string
	emulatorState string
}

func New(version string) *cobra.Command {
	o := &options{}
	root := &cobra.Command{
		Use:           "gpuzap",
		Short:         "Cordon, drain and reset GPUs, the way kubectl does for nodes",
		Version:       version,
		SilenceUsage:  true,
		SilenceErrors: false,
	}
	root.PersistentFlags().StringVar(&o.vendor, "vendor", cmp.Or(os.Getenv("GPUZAP_VENDOR"), "nvidia"),
		"GPU vendor: nvidia, amd or fakenvidia ($GPUZAP_VENDOR)")
	root.PersistentFlags().StringVar(&o.emulatorState, "emulator-state", cmp.Or(os.Getenv("GPUZAP_EMULATOR_STATE"), defaultStatePath()),
		"state file of the fakenvidia emulator ($GPUZAP_EMULATOR_STATE)")
	root.AddCommand(
		newGet(o),
		newCordon(o), newUncordon(o), newDrain(o), newReset(o),
		newEmulator(o),
	)
	return root
}

func (o *options) host() (gpu.Host, error) {
	switch o.vendor {
	case "nvidia":
		return nvidia.New(), nil
	case "amd":
		return amd.New(), nil
	case "fakenvidia":
		return fakenvidia.New(o.emulatorState), nil
	default:
		return nil, fmt.Errorf("unknown vendor %q: want nvidia, amd or fakenvidia", o.vendor)
	}
}

func (o *options) helper(cmd *cobra.Command, timeout time.Duration) (drain.Helper, error) {
	host, err := o.host()
	return drain.Helper{Host: host, Out: cmd.OutOrStdout(), Timeout: timeout}, err
}

func (o *options) selectGPUs(ctx context.Context, host gpu.Host, args []string) ([]gpu.Device, error) {
	all, err := host.Devices(ctx)
	if err != nil {
		return nil, err
	}
	return drain.Select(all, args)
}

func defaultStatePath() string {
	dir := os.Getenv("XDG_STATE_HOME")
	if dir == "" {
		home, _ := os.UserHomeDir()
		dir = filepath.Join(home, ".local", "state")
	}
	return filepath.Join(dir, "gpuzap", "emulator.json")
}
