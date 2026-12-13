package cli

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"k8s.io/apimachinery/pkg/labels"

	"github.com/sugarraysam/gpuzap/drain"
	"github.com/sugarraysam/gpuzap/gpu"
)

type podFlags struct {
	evict, keep string
	grace       time.Duration
}

func (p *podFlags) register(cmd *cobra.Command, grace bool) {
	cmd.Flags().StringVar(&p.evict, "evict-pods", "",
		"label selector of the pods whose containers holding the GPUs are stopped; every pod when empty. "+
			"The kubelet restarts them in place, and they back off until the GPUs are uncordoned")
	cmd.Flags().StringVar(&p.keep, "keep-pods", "",
		"label selector of the pods left running; the reset fails while they hold the GPUs. "+
			"The vendor's daemons, such as nvidia-persistenced, are always kept")
	if grace {
		cmd.Flags().DurationVar(&p.grace, "grace-period", 0,
			"how long a stopped container has to exit before it is killed; 0 uses each pod's terminationGracePeriodSeconds")
	}
}

func (p *podFlags) apply(h *drain.Helper) error {
	var err error
	h.Pods.Evict = labels.Everything()
	if p.evict != "" {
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
	return nil
}

func podString(p *gpu.Pod) string {
	if p == nil {
		return "-"
	}
	return p.Namespace + "/" + p.Name + "/" + p.Container
}

func parsePod(s string, podLabels map[string]string) (*gpu.Pod, error) {
	parts := strings.Split(s, "/")
	if len(parts) != 3 || slices.Contains(parts, "") {
		return nil, fmt.Errorf("pod %q: want NAMESPACE/NAME/CONTAINER", s)
	}
	return &gpu.Pod{Namespace: parts[0], Name: parts[1], UID: "uid-" + parts[1], Container: parts[2], Labels: podLabels}, nil
}
