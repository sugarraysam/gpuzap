package cli

import (
	"time"

	"github.com/spf13/cobra"
	"k8s.io/apimachinery/pkg/labels"

	"github.com/sugarraysam/gpuzap/drain"
	"github.com/sugarraysam/gpuzap/gpu"
)

type podFlags struct {
	evict, keep   selector
	grace         time.Duration
	unloadModules bool
}

func (p *podFlags) register(cmd *cobra.Command, grace bool) {
	p.evict.all = true
	cmd.Flags().Var(&p.evict, "evict-pods",
		"pods whose containers holding the GPUs are stopped: all, or a label selector. Without it, any pod holding them refuses. "+
			"The kubelet restarts them in place, and they back off until the GPUs are uncordoned")
	cmd.Flags().Var(&p.keep, "keep-pods",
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

func (p *podFlags) apply(h *drain.Helper) {
	h.Pods.Evict = p.evict.sel
	h.Pods.Keep = p.keep.sel
	h.GracePeriod = p.grace
	h.UnloadModules = p.unloadModules
}

// selector is a label selector flag; with all set, it also takes "all".
type selector struct {
	all  bool
	text string
	sel  labels.Selector
}

func (s *selector) Set(v string) error {
	if s.all && v == "all" {
		s.text, s.sel = v, labels.Everything()
		return nil
	}
	sel, err := labels.Parse(v)
	if err != nil {
		return err
	}
	s.text, s.sel = v, sel
	return nil
}

func (s *selector) String() string { return s.text }

func (s *selector) Type() string { return "selector" }

func podString(p *gpu.Pod) string {
	if p == nil {
		return "-"
	}
	return p.Namespace + "/" + p.Name + "/" + p.Container
}
