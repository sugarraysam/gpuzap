package kind

import (
	"slices"
	"strings"

	"github.com/sugarraysam/gpuzap/gpu"
)

// Classify gives each holder the first of kinds that knows it.
func Classify(kinds []Kind, holders []gpu.Holder) []Holder {
	out := make([]Holder, len(holders))
	for i, holder := range holders {
		out[i] = Holder{Holder: holder, Action: Block}
		for _, k := range kinds {
			if a, ok := k.Classify(holder); ok {
				out[i].Kind, out[i].Action = k, a
				break
			}
		}
	}
	return out
}

// Of are the holders of kind k.
func Of(holders []Holder, k Kind) []Holder {
	return slices.DeleteFunc(slices.Clone(holders), func(x Holder) bool { return x.Kind != k })
}

// VendorDaemon is a holder the vendor's HolderPolicy keeps by its command.
func VendorDaemon(policy gpu.HolderPolicy, holder gpu.Holder) bool {
	return slices.ContainsFunc(policy.KeepCommands, func(name string) bool { return sameCommand(holder.Command, name) })
}

// sameCommand allows for the kernel truncating comm to 15 bytes.
func sameCommand(comm, name string) bool {
	return comm == name || len(comm) == commLen && strings.HasPrefix(name, comm)
}

const commLen = 15
