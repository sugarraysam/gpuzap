package emulator

import (
	"crypto/sha256"
	"fmt"
	"slices"
	"strconv"

	v1 "github.com/sugarraysam/gpuzap/api/v1"
)

type domainRule int

const (
	perGPU domainRule = iota
	baseboard
	unsupported
)

type Profile struct {
	Name          string
	Model         string
	Description   string
	BDFs          []v1.BDF
	MaxPowerW     int
	FabricManager bool
	domain        domainRule
	domainReason  string
}

const DefaultProfile = "h100-hgx"

var hgxBDFs = []v1.BDF{
	"0000:18:00.0", "0000:2a:00.0", "0000:3a:00.0", "0000:5d:00.0",
	"0000:9a:00.0", "0000:ab:00.0", "0000:ba:00.0", "0000:db:00.0",
}

var profiles = []Profile{
	{
		Name:          "h100-hgx",
		Model:         "NVIDIA H100 80GB HBM3",
		Description:   "8x H100 SXM on an HGX baseboard; single-GPU reset",
		BDFs:          hgxBDFs,
		MaxPowerW:     700,
		FabricManager: true,
		domain:        perGPU,
		domainReason:  "Hopper HGX resets one GPU at a time while Fabric Manager is active",
	},
	{
		Name:          "a100-hgx",
		Model:         "NVIDIA A100-SXM4-80GB",
		Description:   "8x A100 SXM on an HGX baseboard; a reset takes the whole baseboard",
		BDFs:          hgxBDFs,
		MaxPowerW:     400,
		FabricManager: true,
		domain:        baseboard,
		domainReason:  "A100 HGX resets every GPU and NVSwitch on the baseboard together",
	},
	{
		Name:          "gb200-nvl",
		Model:         "NVIDIA GB200",
		Description:   "4x GB200 in an NVL72 rack; reset not supported until tested",
		BDFs:          []v1.BDF{"0008:01:00.0", "0009:01:00.0", "0018:01:00.0", "0019:01:00.0"},
		MaxPowerW:     1200,
		FabricManager: true,
		domain:        unsupported,
		domainReason:  "NVL72 resets touch the NVLink domain and IMEX; untested",
	},
}

func Profiles() []Profile { return slices.Clone(profiles) }

func lookupProfile(name string) (Profile, error) {
	for _, p := range profiles {
		if p.Name == name {
			return p, nil
		}
	}
	return Profile{}, fmt.Errorf("unknown emulator profile %q", name)
}

const (
	nvidiaMajor = 195
	uvmMajor    = 510

	keyPersistence = "persistence_mode"
	keyCompute     = "compute_mode"
	keyPowerLimit  = "power_limit_w"
)

func (p Profile) shared() []v1.CharDev {
	return []v1.CharDev{
		{Path: "/dev/nvidiactl", Major: nvidiaMajor, Minor: 255},
		{Path: "/dev/nvidia-uvm", Major: uvmMajor, Minor: 0},
	}
}

func (p Profile) gpu(i, generation int) v1.GPU {
	return v1.GPU{
		Index:    i,
		BDF:      p.BDFs[i],
		UUID:     fakeUUID(p.Name, i, generation),
		Model:    p.Model,
		Vendor:   "nvidia",
		CharDevs: []v1.CharDev{{Path: "/dev/nvidia" + strconv.Itoa(i), Major: nvidiaMajor, Minor: uint32(i)}}, //nolint:gosec // i < len(BDFs), at most 8
		Shared:   p.shared(),
	}
}

func (p Profile) configuredSettings() v1.Settings {
	return v1.Settings{
		keyPersistence: "Enabled",
		keyCompute:     "Exclusive_Process",
		keyPowerLimit:  strconv.Itoa(p.MaxPowerW - 50),
	}
}

func (p Profile) defaultSettings() v1.Settings {
	return v1.Settings{
		keyPersistence: "Disabled",
		keyCompute:     "Default",
		keyPowerLimit:  strconv.Itoa(p.MaxPowerW),
	}
}

func fakeUUID(profile string, index, generation int) string {
	sum := sha256.Sum256(fmt.Appendf(nil, "%s/%d/%d", profile, index, generation))
	return fmt.Sprintf("GPU-%x-%x-%x-%x-%x", sum[0:4], sum[4:6], sum[6:8], sum[8:10], sum[10:16])
}
