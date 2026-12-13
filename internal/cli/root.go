// Package cli is the gpuzap command line, shaped after kubectl.
package cli

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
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
	lockTimeout   time.Duration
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
	root.PersistentFlags().StringVar(&o.vendor, "vendor", cmp.Or(os.Getenv("GPUZAP_VENDOR"), "auto"),
		"GPU vendor: auto (the loaded driver's), nvidia, amd or fakenvidia ($GPUZAP_VENDOR)")
	root.PersistentFlags().StringVar(&o.emulatorState, "emulator-state", cmp.Or(os.Getenv("GPUZAP_EMULATOR_STATE"), defaultStatePath()),
		"state file of the fakenvidia emulator ($GPUZAP_EMULATOR_STATE)")
	root.PersistentFlags().DurationVar(&o.lockTimeout, "lock-timeout", 0,
		"how long cordon, uncordon, drain and reset wait for another gpuzap run to finish; 0 waits forever")
	root.AddCommand(
		newGet(o),
		newCordon(o), newUncordon(o), newDrain(o), newReset(o),
		newEmulator(o),
	)
	return root
}

func (o *options) host() (gpu.Host, error) {
	vendor := o.vendor
	if vendor == "auto" {
		var err error
		if vendor, err = detectVendor(os.DirFS("/")); err != nil {
			return nil, err
		}
	}
	switch vendor {
	case "nvidia":
		return nvidia.New(), nil
	case "amd":
		return amd.New(), nil
	case "fakenvidia":
		return fakenvidia.New(o.emulatorState), nil
	default:
		return nil, fmt.Errorf("unknown vendor %q: want auto, nvidia, amd or fakenvidia", vendor)
	}
}

var driverFiles = []struct{ vendor, path string }{
	{"nvidia", "proc/driver/nvidia/gpus"},
	{"amd", "sys/class/kfd/kfd/topology/nodes"},
}

func detectVendor(root fs.FS) (string, error) {
	var found []string
	for _, d := range driverFiles {
		if _, err := fs.Stat(root, d.path); err == nil {
			found = append(found, d.vendor)
		}
	}
	switch len(found) {
	case 1:
		return found[0], nil
	case 0:
		return "", errors.New("no NVIDIA or AMD GPU driver loaded; pass --vendor")
	default:
		return "", fmt.Errorf("drivers of %s loaded; pass --vendor", strings.Join(found, " and "))
	}
}

func (o *options) helper(cmd *cobra.Command, timeout time.Duration) (drain.Helper, error) {
	host, err := o.host()
	return drain.Helper{Host: host, Out: cmd.OutOrStdout(), Timeout: timeout, LockTimeout: o.lockTimeout}, err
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
