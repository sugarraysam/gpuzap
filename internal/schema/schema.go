// Package schema holds the JSON that gpuzap writes for others to read: what
// --json prints, and the state it keeps under /run/gpuzap. The JSON Schemas
// in the repository's schema directory are generated from these types.
package schema

import (
	"encoding/json"
	"fmt"
	"reflect"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
)

// BaseURL is where the generated schemas are published, by name.
const BaseURL = "https://raw.githubusercontent.com/sugarraysam/gpuzap/main/schema/"

type GPU struct {
	Name       string `json:"name" jsonschema:"gpuN for /dev/nvidiaN, which need not be the vendor tool's index N"`
	UUID       string `json:"uuid"`
	Model      string `json:"model"`
	PCIAddress string `json:"pci_address"`
	ResetGroup string `json:"reset_group" jsonschema:"the GPUs that reset together share it"`
	Device     string `json:"device" jsonschema:"the device file"`
	Ready      bool   `json:"ready" jsonschema:"the health check passed"`
	Health     string `json:"health,omitempty" jsonschema:"why the health check failed"`
	Cordoned   bool   `json:"cordoned"`
}

type Holder struct {
	GPU       string `json:"gpu"`
	PID       int    `json:"pid,omitempty"`
	Command   string `json:"command,omitempty"`
	Unit      string `json:"unit,omitempty" jsonschema:"the systemd unit of the process"`
	Container string `json:"container,omitempty" jsonschema:"the container ID of the process"`
	Pod       *Pod   `json:"pod,omitempty"`
	Module    string `json:"module,omitempty" jsonschema:"a kernel module that holds the GPU, with no process"`
	Note      string `json:"note,omitempty"`
	OnDrain   string `json:"on_drain" jsonschema:"what a drain does with it: keep, evict or block"`
}

type Pod struct {
	Namespace string            `json:"namespace"`
	Name      string            `json:"name"`
	UID       string            `json:"uid,omitempty"`
	Container string            `json:"container" jsonschema:"the container's name in the pod"`
	Labels    map[string]string `json:"labels,omitempty"`
}

type Host struct {
	Kernel string `json:"kernel" jsonschema:"the release, as uname -r prints it"`
	Driver Driver `json:"driver"`
}

type Driver struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	Gates   []Gate `json:"gates"`
}

type Gate struct {
	Name    string `json:"name"`
	Since   string `json:"since" jsonschema:"the driver or kernel version the behaviour starts at"`
	Applies bool   `json:"applies" jsonschema:"this host runs that version or later"`
	Source  string `json:"source" jsonschema:"a public link to the code or docs that show it"`
}

// State is what gpuzap stopped and starts again at the last uncordon, kept
// in /run/gpuzap/state.json, on tmpfs.
type State struct {
	Version Version      `json:"version"`
	Units   []Unit       `json:"units,omitempty" jsonschema:"the systemd units a drain stopped"`
	Pods    []EvictedPod `json:"pods,omitempty" jsonschema:"the pod containers a drain stopped"`
	Modules []Module     `json:"modules,omitempty" jsonschema:"the kernel modules a drain unloaded"`
}

// Version is the State format; a gpuzap refuses a version it does not know.
type Version int

const StateVersion Version = 1

type Unit struct {
	Name string `json:"name"`
}

type EvictedPod struct {
	Pod
	GracePeriod time.Duration `json:"grace_period,omitempty" jsonschema:"nanoseconds the container gets to stop, then SIGKILL"`
	Held        []string      `json:"held,omitempty" jsonschema:"the device files the container held when stopped"`
}

type Module struct {
	Name   string   `json:"name"`
	Params []string `json:"params,omitempty" jsonschema:"its parameters when unloaded, as name=value"`
}

// Documents maps each schema's file name to the Go type of its document.
var Documents = map[string]reflect.Type{
	"gpus.schema.json":    reflect.TypeFor[[]GPU](),
	"holders.schema.json": reflect.TypeFor[[]Holder](),
	"host.schema.json":    reflect.TypeFor[Host](),
	"state.schema.json":   reflect.TypeFor[State](),
}

// For returns the JSON Schema of the document named name.
func For(name string) (*jsonschema.Schema, error) {
	t, ok := Documents[name]
	if !ok {
		return nil, fmt.Errorf("no schema %q", name)
	}
	var version any = int(StateVersion)
	s, err := jsonschema.ForType(t, &jsonschema.ForOptions{TypeSchemas: map[reflect.Type]*jsonschema.Schema{
		reflect.TypeFor[Version](): {Type: "integer", Const: &version},
	}})
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	s.Schema = "https://json-schema.org/draft/2020-12/schema"
	s.ID = BaseURL + name
	return s, nil
}

// Validate checks the JSON document data against the schema named name.
func Validate(name string, data []byte) error {
	s, err := For(name)
	if err != nil {
		return err
	}
	resolved, err := s.Resolve(nil)
	if err != nil {
		return err
	}
	var doc any
	if err := json.Unmarshal(data, &doc); err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	if err := resolved.Validate(doc); err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	return nil
}
