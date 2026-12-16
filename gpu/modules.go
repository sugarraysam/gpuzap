package gpu

import "context"

// ModuleManager unloads the kernel modules a drain takes out of the way and
// loads them again. Like UnitManager, it loads only what it unloaded.
type ModuleManager interface {
	// UnloadModule records the module's parameters, then unloads it. It
	// refuses while anything uses the module.
	UnloadModule(ctx context.Context, name string) error
	// LoadModule loads the module with the recorded parameters if gpuzap
	// unloaded it, then forgets it.
	LoadModule(ctx context.Context, name string) error
}
