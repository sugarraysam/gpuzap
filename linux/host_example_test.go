package linux_test

import (
	"context"
	"errors"
	"fmt"

	"github.com/sugarraysam/gpuzap/gpu"
	"github.com/sugarraysam/gpuzap/linux"
)

type myDevices struct{}

func (myDevices) Devices(context.Context) ([]gpu.Device, error) {
	return nil, errors.New("list your GPUs here")
}

// A vendor outside this module implements gpu.DeviceLister and gpu.Device,
// and gets cordon, holders and units from linux.NewHost. Hand the result to
// drain.Helper.
func ExampleNewHost() {
	var host gpu.Host = linux.NewHost(myDevices{}, gpu.HolderPolicy{StopUnits: []string{"my-monitoring.service"}})
	_, err := host.Devices(context.Background())
	fmt.Println(host.HolderPolicy().StopUnits, err)
	// Output: [my-monitoring.service] list your GPUs here
}
