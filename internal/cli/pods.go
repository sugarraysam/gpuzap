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
		"stop the Kubernetes containers holding the GPUs whose pods match this label selector ('' for every pod); "+
			"the kubelet restarts them in place, and they back off until the GPUs are uncordoned. Only for pods with restartPolicy Always")
	cmd.Flags().StringVar(&p.keep, "keep-pods", "",
		"leave the Kubernetes containers whose pods match this label selector running, such as a driver container's nvidia-persistenced")
	if grace {
		cmd.Flags().DurationVar(&p.grace, "grace-period", 0,
			"how long a stopped container has to exit before it is killed; 0 uses each pod's terminationGracePeriodSeconds")
	}
}

// apply: a selector flag left out picks no pod, and an empty one every pod.
func (p *podFlags) apply(cmd *cobra.Command, h *drain.Helper) error {
	parse := func(flag, value string) (labels.Selector, error) {
		if !cmd.Flags().Changed(flag) {
			return nil, nil
		}
		sel, err := labels.Parse(value)
		if err != nil {
			return nil, fmt.Errorf("--%s: %w", flag, err)
		}
		return sel, nil
	}
	var err error
	if h.Pods.Evict, err = parse("evict-pods", p.evict); err != nil {
		return err
	}
	if h.Pods.Keep, err = parse("keep-pods", p.keep); err != nil {
		return err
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
