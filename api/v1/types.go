// Package v1 is the gpuzap JSON contract: the data every command reads and emits.
package v1

import (
	"strconv"
	"time"
)

const APIVersion = "gpuzap/v1"

type TypeMeta struct {
	APIVersion string `json:"apiVersion"`
	Kind       string `json:"kind"`
}

// BDF is a PCI address, domain:bus:device.function, e.g. 0000:18:00.0.
type BDF string

type CharDev struct {
	Path  string `json:"path"`
	Major uint32 `json:"major"`
	Minor uint32 `json:"minor"`
}

func (c CharDev) Same(o CharDev) bool { return c.Major == o.Major && c.Minor == o.Minor }

type GPU struct {
	Index    int       `json:"index"`
	BDF      BDF       `json:"bdf"`
	UUID     string    `json:"uuid"`
	Model    string    `json:"model"`
	Vendor   string    `json:"vendor"`
	CharDevs []CharDev `json:"charDevs"`
	// Shared are nodes every GPU on the host depends on (nvidiactl, nvidia-uvm, kfd).
	Shared []CharDev `json:"shared,omitempty"`
	Faults []string  `json:"faults,omitempty"`
}

func (g GPU) Name() string { return "gpu/" + strconv.Itoa(g.Index) }

func (g GPU) Healthy() bool { return len(g.Faults) == 0 }

// Domain is the set of GPUs one reset takes down together.
type Domain struct {
	ID     string `json:"id"`
	GPUs   []BDF  `json:"gpus"`
	Reason string `json:"reason"`
}

// Settings are the per-GPU knobs a reset wipes, keyed by vendor-defined names.
type Settings map[string]string

type Cordon struct {
	GPU    BDF       `json:"gpu"`
	Reason string    `json:"reason,omitempty"`
	Since  time.Time `json:"since"`
}

type PodRef struct {
	Namespace string            `json:"namespace"`
	Name      string            `json:"name"`
	Container string            `json:"container,omitempty"`
	Labels    map[string]string `json:"labels,omitempty"`
}

func (p PodRef) String() string { return p.Namespace + "/" + p.Name }

// Holder is anything keeping a GPU character device open: a process, or a kernel module (PID 0).
type Holder struct {
	PID      int       `json:"pid"`
	Comm     string    `json:"comm"`
	Unit     string    `json:"unit,omitempty"`
	Pod      *PodRef   `json:"pod,omitempty"`
	Kernel   string    `json:"kernel,omitempty"`
	CharDevs []CharDev `json:"charDevs"`
}

func (h Holder) Owner() string {
	switch {
	case h.Kernel != "":
		return "kernel/" + h.Kernel
	case h.Pod != nil:
		return "pod/" + h.Pod.String()
	case h.Unit != "":
		return "unit/" + h.Unit
	default:
		return "pid/" + strconv.Itoa(h.PID)
	}
}

type HolderKind string

const (
	HolderVendor  HolderKind = "Vendor"
	HolderUnit    HolderKind = "Unit"
	HolderPod     HolderKind = "Pod"
	HolderProcess HolderKind = "Process"
	HolderKernel  HolderKind = "Kernel"
)

type Action string

const (
	ActionKeep  Action = "Keep"
	ActionEvict Action = "Evict"
	ActionBlock Action = "Block"
)

type Decision struct {
	Kind   HolderKind   `json:"kind"`
	Action Action       `json:"action"`
	Class  FailureClass `json:"failureClass,omitempty"`
	Reason string       `json:"reason"`
}

type HolderStatus struct {
	Holder
	GPUs     []string `json:"gpus"`
	Decision Decision `json:"decision"`
}

type HolderList struct {
	TypeMeta
	Items []HolderStatus `json:"items"`
}

// Eviction records a unit gpuzap stopped, so uncordon can start it again.
type Eviction struct {
	Unit string    `json:"unit"`
	GPUs []BDF     `json:"gpus"`
	At   time.Time `json:"at"`
}

type GPUStatus struct {
	GPU
	Cordon    *Cordon        `json:"cordon,omitempty"`
	Settings  Settings       `json:"settings,omitempty"`
	Holders   []HolderStatus `json:"holders"`
	Evictions []Eviction     `json:"evictions,omitempty"`
}

func (s GPUStatus) Status() string {
	st := "Ready"
	if !s.Healthy() {
		st = "Unhealthy"
	}
	if s.Cordon != nil {
		st += ",Cordoned"
	}
	return st
}

type GPUList struct {
	TypeMeta
	Items []GPUStatus `json:"items"`
}

type Operation string

const (
	OpCordon   Operation = "Cordon"
	OpUncordon Operation = "Uncordon"
	OpDrain    Operation = "Drain"
	OpReset    Operation = "Reset"
)

type Phase string

const (
	PhaseResolving Phase = "Resolving"
	PhaseCordoning Phase = "Cordoning"
	PhaseDraining  Phase = "Draining"
	PhaseResetting Phase = "Resetting"
	PhaseVerifying Phase = "Verifying"
	PhaseRestoring Phase = "Restoring"
	PhaseSucceeded Phase = "Succeeded"
	PhaseFailed    Phase = "Failed"
)

type FailureClass string

const (
	// Refusals: nothing on the host was changed for good.
	FailureBusy                FailureClass = "Busy"
	FailureDomainUnsupported   FailureClass = "DomainUnsupported"
	FailureWorkloadHoldsDevice FailureClass = "WorkloadHoldsDevice"
	FailureInfraHolderPresent  FailureClass = "InfraHolderPresent"
	FailureUnknownHolder       FailureClass = "UnknownHolder"
	FailureKernelHolder        FailureClass = "KernelHolder"
	FailureDrainTimeout        FailureClass = "DrainTimeout"
	FailureHostError           FailureClass = "HostError"

	// Failures after the reset began: the GPUs stay cordoned.
	FailureResetRejected      FailureClass = "ResetRejected"
	FailurePostResetUnhealthy FailureClass = "PostResetUnhealthy"
	FailureRestoreFailed      FailureClass = "RestoreFailed"
)

type Failure struct {
	Class   FailureClass `json:"class"`
	Phase   Phase        `json:"phase"`
	Message string       `json:"message"`
}

type Event struct {
	Time    time.Time `json:"time"`
	Phase   Phase     `json:"phase"`
	Object  string    `json:"object"`
	Message string    `json:"message"`
}

type Report struct {
	TypeMeta
	Operation  Operation        `json:"operation"`
	DryRun     bool             `json:"dryRun,omitempty"`
	Phase      Phase            `json:"phase"`
	Failure    *Failure         `json:"failure,omitempty"`
	GPUs       []string         `json:"gpus"`
	Domains    []Domain         `json:"domains,omitempty"`
	Holders    []HolderStatus   `json:"holders,omitempty"`
	Snapshots  map[BDF]Settings `json:"snapshots,omitempty"`
	Events     []Event          `json:"events"`
	StartedAt  time.Time        `json:"startedAt"`
	FinishedAt time.Time        `json:"finishedAt"`
}

func (r Report) Succeeded() bool { return r.Phase == PhaseSucceeded }
