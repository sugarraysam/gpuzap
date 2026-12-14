package drain

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/sugarraysam/gpuzap/gpu"
)

// Select picks devices by name, UUID or PCI address, or every device for "all".
func Select(devices []gpu.Device, args []string) ([]gpu.Device, error) {
	if len(args) == 0 {
		return nil, errors.New("name at least one GPU, or all")
	}
	if slices.Contains(args, "all") {
		if len(args) > 1 {
			return nil, errors.New("all already names every GPU; pass it alone")
		}
		return devices, nil
	}
	var picked []gpu.Device
	for _, arg := range args {
		i := slices.IndexFunc(devices, func(d gpu.Device) bool { return matches(d.Info(), arg) })
		if i < 0 {
			return nil, fmt.Errorf("no GPU %q", arg)
		}
		if !slices.Contains(picked, devices[i]) {
			picked = append(picked, devices[i])
		}
	}
	return picked, nil
}

func matches(info gpu.DeviceInfo, arg string) bool {
	for _, id := range []string{info.Name, info.UUID, info.PCIAddress} {
		if strings.EqualFold(id, arg) {
			return true
		}
	}
	return false
}
