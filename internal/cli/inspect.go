package cli

import (
	"fmt"

	"github.com/spf13/cobra"

	v1 "github.com/sugarraysam/gpuzap/api/v1"
)

// trimResource lets `gpuzap get gpus` read like `kubectl get nodes`.
func trimResource(args []string) []string {
	if len(args) > 0 && (args[0] == "gpus" || args[0] == "gpu") {
		return args[1:]
	}
	return args
}

func newGetCommand(o *options) *cobra.Command {
	return &cobra.Command{
		Use:     "get [gpus] [GPU...]",
		Aliases: []string{"list", "ls"},
		Short:   "List GPUs with their status and holders",
		Example: `  gpuzap get
  gpuzap get gpus -o wide
  gpuzap get gpu/0 gpu/3 -o json`,
		ValidArgsFunction: o.completeGPUs,
		RunE: func(cmd *cobra.Command, args []string) error {
			eng, err := o.engine(false)
			if err != nil {
				return err
			}
			items, err := eng.List(cmd.Context(), trimResource(args))
			if err != nil {
				return err
			}
			if o.output == outputJSON {
				return printJSON(o.stdout, v1.GPUList{APIVersion: v1.APIVersion, Kind: "GPUList", Items: items})
			}
			return printGPUs(o.stdout, items, o.output == outputWide)
		},
	}
}

func newDescribeCommand(o *options) *cobra.Command {
	return &cobra.Command{
		Use:               "describe GPU...",
		Short:             "Show one GPU in detail: cordon, settings, holders and evicted units",
		Example:           `  gpuzap describe gpu/0`,
		Args:              cobra.MinimumNArgs(1),
		ValidArgsFunction: o.completeGPUs,
		RunE: func(cmd *cobra.Command, args []string) error {
			eng, err := o.engine(false)
			if err != nil {
				return err
			}
			items, err := eng.List(cmd.Context(), trimResource(args))
			if err != nil {
				return err
			}
			if o.output == outputJSON {
				return printJSON(o.stdout, v1.GPUList{APIVersion: v1.APIVersion, Kind: "GPUList", Items: items})
			}
			for i, s := range items {
				if i > 0 {
					fmt.Fprintln(o.stdout)
				}
				if err := printDescribe(o.stdout, s); err != nil {
					return err
				}
			}
			return nil
		},
	}
}

func newHoldersCommand(o *options) *cobra.Command {
	return &cobra.Command{
		Use:   "holders [GPU...]",
		Short: "List who holds GPUs open and what a drain would do with each",
		Example: `  gpuzap holders
  gpuzap holders gpu/1 -o wide`,
		ValidArgsFunction: o.completeGPUs,
		RunE: func(cmd *cobra.Command, args []string) error {
			eng, err := o.engine(false)
			if err != nil {
				return err
			}
			hs, err := eng.Holders(cmd.Context(), args)
			if err != nil {
				return err
			}
			if o.output == outputJSON {
				return printJSON(o.stdout, v1.HolderList{APIVersion: v1.APIVersion, Kind: "HolderList", Items: hs})
			}
			return printHolders(o.stdout, hs, o.output == outputWide)
		},
	}
}
