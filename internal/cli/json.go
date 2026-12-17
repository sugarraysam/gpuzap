package cli

import (
	"encoding/json"
	"io"
)

// The views are what --json prints: the CLI's contract, apart from the gpu types.
type gpuView struct {
	Name       string `json:"name"`
	UUID       string `json:"uuid"`
	Model      string `json:"model"`
	PCIAddress string `json:"pci_address"`
	ResetGroup string `json:"reset_group"`
	Device     string `json:"device"`
	Ready      bool   `json:"ready"`
	Health     string `json:"health,omitempty"`
	Cordoned   bool   `json:"cordoned"`
}

type holderView struct {
	GPU       string   `json:"gpu"`
	PID       int      `json:"pid,omitempty"`
	Command   string   `json:"command,omitempty"`
	Unit      string   `json:"unit,omitempty"`
	Container string   `json:"container,omitempty"`
	Pod       *podView `json:"pod,omitempty"`
	Module    string   `json:"module,omitempty"`
	Note      string   `json:"note,omitempty"`
	OnDrain   string   `json:"on_drain"`
}

type podView struct {
	Namespace string            `json:"namespace"`
	Name      string            `json:"name"`
	UID       string            `json:"uid,omitempty"`
	Container string            `json:"container"`
	Labels    map[string]string `json:"labels,omitempty"`
}

type hostView struct {
	Kernel string     `json:"kernel"`
	Driver driverView `json:"driver"`
}

type driverView struct {
	Name    string     `json:"name"`
	Version string     `json:"version"`
	Gates   []gateView `json:"gates"`
}

type gateView struct {
	Name    string `json:"name"`
	Since   string `json:"since"`
	Applies bool   `json:"applies"`
	Source  string `json:"source"`
}

func writeJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}
