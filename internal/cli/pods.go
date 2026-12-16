package cli

import (
	"fmt"
	"time"

	"github.com/spf13/cobra"
	"k8s.io/apimachinery/pkg/labels"

	"github.com/sugarraysam/gpuzap/drain"
	"github.com/sugarraysam/gpuzap/gpu"
)

type podFlags struct {
	evict, keep   string
	grace         time.Duration
	unloadModules bool
}

func (p *podFlags) register(cmd *cobra.Command, grace bool) {
	cmd.Flags().StringVar(&p.evict, "evict-pods", "",
		"pods whose containers holding the GPUs are stopped: all, or a label selector. Without it, any pod holding them refuses. "+
			"The kubelet restarts them in place, and they back off until the GPUs are uncordoned")
	cmd.Flags().StringVar(&p.keep, "keep-pods", "",
		"label selector of the pods left running; the reset fails while they hold the GPUs. "+
			"The vendor's daemons, such as nvidia-persistenced, are always kept")
	if grace {
		cmd.Flags().DurationVar(&p.grace, "grace-period", 0,
			"how long a stopped container has to exit before it is killed; 0 uses each pod's terminationGracePeriodSeconds")
	}
	cmd.Flags().BoolVar(&p.unloadModules, "unload-modules", false,
		"let the drain unload the kernel modules holding the GPUs, such as nvidia_drm; the last uncordon loads them again. "+
			"While one is out, it is out for every GPU of the host")
}

func (p *podFlags) apply(h *drain.Helper) error {
	var err error
	switch p.evict {
	case "":
	case "all":
		h.Pods.Evict = labels.Everything()
	default:
		if h.Pods.Evict, err = labels.Parse(p.evict); err != nil {
			return fmt.Errorf("--evict-pods: %w", err)
		}
	}
	if p.keep != "" {
		if h.Pods.Keep, err = labels.Parse(p.keep); err != nil {
			return fmt.Errorf("--keep-pods: %w", err)
		}
	}
	h.GracePeriod = p.grace
	h.UnloadModules = p.unloadModules
	return nil
}

func podString(p *gpu.Pod) string {
	if p == nil {
		return "-"
	}
	return p.Namespace + "/" + p.Name + "/" + p.Container
}
