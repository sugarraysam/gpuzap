package gpu

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	v1 "github.com/sugarraysam/gpuzap/api/v1"
)

// Select resolves user arguments to GPUs. Each argument is "all", an index ("3"),
// a name ("gpu/3"), a PCI address or a UUID. The result is ordered by index without duplicates.
func Select(all []v1.GPU, args []string) ([]v1.GPU, error) {
	if len(args) == 0 {
		return nil, fmt.Errorf("%w: no GPU given (use an index, gpu/N, a PCI address, a UUID or all)", ErrNotFound)
	}
	picked := map[int]v1.GPU{}
	for _, arg := range args {
		if arg == "all" {
			for _, g := range all {
				picked[g.Index] = g
			}
			continue
		}
		g, ok := find(all, arg)
		if !ok {
			return nil, fmt.Errorf("%w: %q", ErrNotFound, arg)
		}
		picked[g.Index] = g
	}
	out := make([]v1.GPU, 0, len(picked))
	for _, g := range picked {
		out = append(out, g)
	}
	slices.SortFunc(out, func(a, b v1.GPU) int { return a.Index - b.Index })
	return out, nil
}

func find(all []v1.GPU, arg string) (v1.GPU, bool) {
	idx, err := strconv.Atoi(strings.TrimPrefix(arg, "gpu/"))
	for _, g := range all {
		switch {
		case err == nil && g.Index == idx,
			strings.EqualFold(string(g.BDF), arg),
			strings.EqualFold(g.UUID, arg):
			return g, true
		}
	}
	return v1.GPU{}, false
}

func BDFs(gpus []v1.GPU) []v1.BDF {
	out := make([]v1.BDF, len(gpus))
	for i, g := range gpus {
		out[i] = g.BDF
	}
	return out
}

func Names(gpus []v1.GPU) []string {
	out := make([]string, len(gpus))
	for i, g := range gpus {
		out[i] = g.Name()
	}
	return out
}
