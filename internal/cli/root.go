// Package cli is the gpuzap command line, shaped after kubectl.
package cli

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"maps"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/sugarraysam/gpuzap/drain"
	"github.com/sugarraysam/gpuzap/gpu"
	"github.com/sugarraysam/gpuzap/vendors/amd"
	"github.com/sugarraysam/gpuzap/vendors/nvidia"
)

type options struct {
	vendor      string
	lockTimeout time.Duration
	logLevel    slog.Level
	json        bool
	// extraVendors are vendors only a development build has.
	extraVendors map[string]func() gpu.Host
}

func New(version string) *cobra.Command {
	o := &options{}
	root := &cobra.Command{
		Use:           "gpuzap",
		Short:         "Cordon, drain and reset GPUs, the way kubectl does for nodes",
		Version:       version,
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	root.SetFlagErrorFunc(func(_ *cobra.Command, err error) error { return usage(err) })
	addEmulator(root, o)
	root.PersistentFlags().StringVar(&o.vendor, "vendor", cmp.Or(os.Getenv("GPUZAP_VENDOR"), "auto"),
		"GPU vendor: auto (the loaded driver's), "+strings.Join(o.vendors(), ", ")+" ($GPUZAP_VENDOR)")
	root.PersistentFlags().DurationVar(&o.lockTimeout, "lock-timeout", 0,
		"how long cordon, uncordon, drain and reset wait for another gpuzap run to finish; 0 waits forever")
	root.PersistentFlags().TextVar(&o.logLevel, "log-level", slog.LevelInfo,
		"what gpuzap logs to stderr: debug, info, warn or error. Results, such as get's tables, go to stdout")
	root.PersistentFlags().BoolVar(&o.json, "json", false,
		"print results as JSON on stdout, and log to stderr as JSON lines, an error included")
	root.AddCommand(
		newGet(o),
		newCordon(o), newUncordon(o), newDrain(o), newReset(o),
	)
	return root
}

func (o *options) vendors() []string {
	return append([]string{"nvidia", "amd"}, slices.Sorted(maps.Keys(o.extraVendors))...)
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
	}
	if host, ok := o.extraVendors[vendor]; ok {
		return host(), nil
	}
	return nil, fmt.Errorf("unknown vendor %q: want auto, %s", vendor, strings.Join(o.vendors(), ", "))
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
	return drain.Helper{Host: host, Log: o.logger(cmd), Timeout: timeout, LockTimeout: o.lockTimeout}, err
}

func (o *options) logger(cmd *cobra.Command) *slog.Logger {
	opts := &slog.HandlerOptions{Level: o.logLevel}
	if o.json {
		return slog.New(slog.NewJSONHandler(cmd.ErrOrStderr(), opts))
	}
	return slog.New(slog.NewTextHandler(cmd.ErrOrStderr(), opts))
}

// Execute runs the command and reports its error on stderr: a JSON record
// with --json, cobra's "Error: " line without.
func Execute(ctx context.Context, root *cobra.Command) error {
	cmd, err := root.ExecuteContextC(ctx)
	if err == nil {
		return nil
	}
	if asJSON, _ := cmd.Flags().GetBool("json"); asJSON {
		slog.New(slog.NewJSONHandler(cmd.ErrOrStderr(), nil)).Error(err.Error())
		return err
	}
	cmd.PrintErrln(cmd.ErrPrefix(), err.Error())
	return err
}

func selectGPUs(ctx context.Context, host gpu.Host, args []string) ([]gpu.Device, error) {
	all, err := host.Devices(ctx)
	if err != nil {
		return nil, err
	}
	gpus, err := drain.Select(all, args)
	return gpus, usage(err)
}
