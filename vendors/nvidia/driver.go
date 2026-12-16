package nvidia

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"strings"

	"github.com/sugarraysam/gpuzap/gpu"
	"github.com/sugarraysam/gpuzap/internal/gate"
	"github.com/sugarraysam/gpuzap/internal/nvidiadrm"
)

// driverVersion reads the loaded driver's version from the module, or from
// the driver's procfs file (ASSUMPTIONS.md N14).
func driverVersion(root fs.FS) (gate.Version, error) {
	if data, err := fs.ReadFile(root, "sys/module/nvidia/version"); err == nil {
		return gate.Parse(string(data))
	}
	data, err := fs.ReadFile(root, "proc/driver/nvidia/version")
	if errors.Is(err, fs.ErrNotExist) {
		return gate.Version{}, fmt.Errorf("no NVIDIA driver loaded: %w", err)
	}
	if err != nil {
		return gate.Version{}, err
	}
	first, _, _ := strings.Cut(string(data), "\n")
	for field := range strings.FieldsSeq(strings.TrimPrefix(first, "NVRM version:")) {
		if v, err := gate.Parse(field); err == nil && strings.Contains(v.String(), ".") {
			return v, nil
		}
	}
	return gate.Version{}, fmt.Errorf("proc/driver/nvidia/version: %q: %w", first, gate.ErrNoVersion)
}

func (d devices) Driver(context.Context) (gpu.DriverInfo, error) {
	info := gpu.DriverInfo{Name: "nvidia"}
	v, err := driverVersion(d.root)
	if err != nil {
		return info, err
	}
	info.Version, info.Gates = v.String(), gate.Statuses(v, nvidiadrm.ResetAware)
	return info, nil
}
