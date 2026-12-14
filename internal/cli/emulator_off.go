//go:build !emulator

package cli

import "github.com/spf13/cobra"

func addEmulator(*cobra.Command, *options) {}
