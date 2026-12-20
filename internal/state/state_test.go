package state_test

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/sugarraysam/gpuzap/internal/schema"
	"github.com/sugarraysam/gpuzap/internal/state"
)

func TestUpdate(t *testing.T) {
	addUnit := func(s *schema.State) error {
		s.Units = append(s.Units, schema.Unit{Name: "nvidia-dcgm.service"})
		return nil
	}
	tests := []struct {
		name    string
		before  string
		change  func(*schema.State) error
		want    string
		wantErr string
	}{
		{
			name:   "the first record writes the file",
			change: addUnit,
			want:   `{"version":1,"units":[{"name":"nvidia-dcgm.service"}]}`,
		},
		{
			name:   "the last record gone removes the file",
			before: `{"version":1,"units":[{"name":"nvidia-dcgm.service"}]}`,
			change: func(s *schema.State) error { s.Units = nil; return nil },
		},
		{
			name:    "a version this gpuzap does not know is refused",
			before:  `{"version":2,"units":[{"name":"nvidia-dcgm.service"}]}`,
			change:  addUnit,
			want:    `{"version":2,"units":[{"name":"nvidia-dcgm.service"}]}`,
			wantErr: "version 2, this gpuzap knows 1",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := state.File{Path: filepath.Join(t.TempDir(), "state.json")}
			if tt.before != "" {
				require.NoError(t, os.WriteFile(f.Path, []byte(tt.before), 0o600))
			}

			err := f.Update(tt.change)
			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
			} else {
				require.NoError(t, err)
			}
			if tt.want == "" {
				require.NoFileExists(t, f.Path)
			} else {
				data, err := os.ReadFile(f.Path)
				require.NoError(t, err)
				require.JSONEq(t, tt.want, string(data))
				if tt.wantErr == "" {
					require.NoError(t, schema.Validate("state.schema.json", data))
				}
			}
		})
	}
}

func TestReadWithNoFileIsEmpty(t *testing.T) {
	s, err := state.File{Path: filepath.Join(t.TempDir(), "state.json")}.Read()
	require.NoError(t, err)
	require.Equal(t, schema.State{Version: schema.StateVersion}, s)
}

func TestConcurrentUpdatesKeepEveryRecord(t *testing.T) {
	f := state.File{Path: filepath.Join(t.TempDir(), "state.json")}
	var wg sync.WaitGroup
	for i := range 16 {
		wg.Go(func() {
			require.NoError(t, f.Update(func(s *schema.State) error {
				s.Pods = append(s.Pods, schema.EvictedPod{Namespace: "ml", Name: fmt.Sprint("trainer-", i), Container: "c"})
				return nil
			}))
		})
	}
	wg.Wait()
	s, err := f.Read()
	require.NoError(t, err)
	require.Len(t, s.Pods, 16)
}
