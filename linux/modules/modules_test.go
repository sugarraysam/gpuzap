package modules_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/sugarraysam/gpuzap/internal/schema"
	"github.com/sugarraysam/gpuzap/linux/modules"
)

type fakeKernel struct {
	sys      string
	unloaded []string
	loaded   map[string][]string
}

// module writes /sys/module/name as the kernel shows a loaded module.
func (k *fakeKernel) module(t *testing.T, name, refcnt string, holders []string, params map[string]string) {
	t.Helper()
	dir := filepath.Join(k.sys, name)
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "holders"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "parameters"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "refcnt"), []byte(refcnt+"\n"), 0o644))
	for _, h := range holders {
		require.NoError(t, os.WriteFile(filepath.Join(dir, "holders", h), nil, 0o644))
	}
	for k, v := range params {
		require.NoError(t, os.WriteFile(filepath.Join(dir, "parameters", k), []byte(v+"\n"), 0o644))
	}
}

func (k *fakeKernel) unloader(stateFile string) modules.Unloader {
	return modules.Unloader{
		StateFile: stateFile,
		SysModule: k.sys,
		Unload: func(name string) error {
			k.unloaded = append(k.unloaded, name)
			return os.RemoveAll(filepath.Join(k.sys, name))
		},
		Load: func(_ context.Context, name string, params []string) error {
			k.loaded[name] = params
			return os.MkdirAll(filepath.Join(k.sys, name), 0o755)
		},
	}
}

func TestUnloadThenLoad(t *testing.T) {
	tests := []struct {
		name       string
		refcnt     string
		holders    []string
		absent     bool
		wantErr    string
		wantParams []string
	}{
		{name: "an idle module, with its parameters", refcnt: "0", wantParams: []string{"fbdev=Y", "modeset=Y"}},
		{name: "a module another one depends on", refcnt: "1", holders: []string{"some_driver"}, wantErr: "unload nvidia_drm: in use by some_driver"},
		{name: "a module with open device files", refcnt: "2", wantErr: "unload nvidia_drm: in use: 2 references, such as open device files"},
		{name: "a module that is not loaded", absent: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			k := &fakeKernel{sys: t.TempDir(), loaded: map[string][]string{}}
			if !tt.absent {
				k.module(t, "nvidia_drm", tt.refcnt, tt.holders, map[string]string{"modeset": "Y", "fbdev": "Y"})
			}
			u := k.unloader(filepath.Join(t.TempDir(), "run", "state.json"))

			err := u.UnloadModule(t.Context(), "nvidia_drm")
			if tt.wantErr != "" {
				require.EqualError(t, err, tt.wantErr)
				require.ErrorIs(t, err, modules.ErrInUse)
				require.Empty(t, k.unloaded)
				require.NoFileExists(t, u.StateFile)
				return
			}
			require.NoError(t, err)
			if tt.absent {
				require.Empty(t, k.unloaded)
				require.NoError(t, u.LoadModule(t.Context(), "nvidia_drm"))
				require.Empty(t, k.loaded, "gpuzap loads only what it unloaded")
				return
			}
			require.Equal(t, []string{"nvidia_drm"}, k.unloaded)
			data, err := os.ReadFile(u.StateFile)
			require.NoError(t, err)
			require.NoError(t, schema.Validate("state.schema.json", data))
			require.JSONEq(t, `{"version":1,"modules":[{"name":"nvidia_drm","params":["fbdev=Y","modeset=Y"]}]}`, string(data))

			require.NoError(t, u.LoadModule(t.Context(), "nvidia_drm"))
			require.Equal(t, tt.wantParams, k.loaded["nvidia_drm"])
			require.NoFileExists(t, u.StateFile, "an empty state leaves no file")
			require.NoError(t, u.LoadModule(t.Context(), "nvidia_drm"))
			require.Len(t, k.loaded, 1)
		})
	}
}

func TestLoadForgetsAModuleSomeoneElseLoaded(t *testing.T) {
	k := &fakeKernel{sys: t.TempDir(), loaded: map[string][]string{}}
	k.module(t, "nvidia_drm", "0", nil, nil)
	u := k.unloader(filepath.Join(t.TempDir(), "state.json"))
	require.NoError(t, u.UnloadModule(t.Context(), "nvidia_drm"))
	k.module(t, "nvidia_drm", "0", nil, nil)

	require.NoError(t, u.LoadModule(t.Context(), "nvidia_drm"))
	require.Empty(t, k.loaded)
	require.NoFileExists(t, u.StateFile)
}
