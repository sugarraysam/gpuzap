package engine

import (
	"slices"
	"time"

	v1 "github.com/sugarraysam/gpuzap/api/v1"
)

// Policy is the site-specific part of a drain: who may be evicted and who blocks.
type Policy struct {
	// EvictableUnits are systemd units gpuzap may stop and later restart.
	EvictableUnits []string
	// InfraPodLabels marks pods an orchestrator should have drained before calling gpuzap.
	InfraPodLabels map[string]string
	// SharedDevicesHoldGPU counts a holder of nvidiactl / nvidia-uvm as holding every GPU.
	SharedDevicesHoldGPU bool
	DrainTimeout         time.Duration
	DrainPoll            time.Duration
}

func DefaultPolicy() Policy {
	return Policy{
		EvictableUnits: []string{"nvidia-dcgm.service", "dcgm-exporter.service"},
		DrainTimeout:   30 * time.Second,
		DrainPoll:      500 * time.Millisecond,
	}
}

func (p Policy) Decide(h v1.Holder, vendor bool) v1.Decision {
	switch {
	case h.Kernel != "":
		return v1.Decision{Kind: v1.HolderKernel, Action: v1.ActionBlock, Class: v1.FailureKernelHolder, Reason: "kernel reference; gpuzap cannot release it"}
	case vendor:
		return v1.Decision{Kind: v1.HolderVendor, Action: v1.ActionKeep, Reason: "vendor daemon; stays up across a reset"}
	case h.Pod != nil && p.isInfraPod(h.Pod):
		return v1.Decision{Kind: v1.HolderPod, Action: v1.ActionBlock, Class: v1.FailureInfraHolderPresent, Reason: "infrastructure pod; drain it from the orchestrator first"}
	case h.Pod != nil:
		return v1.Decision{Kind: v1.HolderPod, Action: v1.ActionBlock, Class: v1.FailureWorkloadHoldsDevice, Reason: "workload; gpuzap never stops workloads"}
	case h.Unit != "" && slices.Contains(p.EvictableUnits, h.Unit):
		return v1.Decision{Kind: v1.HolderUnit, Action: v1.ActionEvict, Reason: "evictable unit; stopped now, restarted on uncordon"}
	case h.Unit != "":
		return v1.Decision{Kind: v1.HolderUnit, Action: v1.ActionBlock, Class: v1.FailureUnknownHolder, Reason: "unit is not in the evictable list"}
	default:
		return v1.Decision{Kind: v1.HolderProcess, Action: v1.ActionBlock, Class: v1.FailureUnknownHolder, Reason: "unknown process"}
	}
}

func (p Policy) isInfraPod(pod *v1.PodRef) bool {
	if len(p.InfraPodLabels) == 0 {
		return false
	}
	for k, v := range p.InfraPodLabels {
		if pod.Labels[k] != v {
			return false
		}
	}
	return true
}

var blockSeverity = []v1.FailureClass{
	v1.FailureKernelHolder,
	v1.FailureWorkloadHoldsDevice,
	v1.FailureInfraHolderPresent,
	v1.FailureUnknownHolder,
}

// worstBlock returns the most severe refusal among holders, and the holders it applies to.
func worstBlock(hs []v1.HolderStatus) (v1.FailureClass, []v1.HolderStatus) {
	byClass := map[v1.FailureClass][]v1.HolderStatus{}
	for _, h := range hs {
		if h.Decision.Action == v1.ActionBlock {
			byClass[h.Decision.Class] = append(byClass[h.Decision.Class], h)
		}
	}
	for _, c := range blockSeverity {
		if len(byClass[c]) > 0 {
			return c, byClass[c]
		}
	}
	return "", nil
}
