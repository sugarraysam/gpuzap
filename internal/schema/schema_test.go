package schema_test

import (
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/sugarraysam/gpuzap/internal/schema"
)

var update = flag.Bool("update", false, "rewrite the committed schemas from the Go types")

const dir = "../../schema"

func TestCommittedSchemasMatchTheTypes(t *testing.T) {
	for name := range schema.Documents {
		t.Run(name, func(t *testing.T) {
			s, err := schema.For(name)
			require.NoError(t, err)
			want, err := json.MarshalIndent(s, "", "  ")
			require.NoError(t, err)
			want = append(want, '\n')
			path := filepath.Join(dir, name)
			if *update {
				require.NoError(t, os.WriteFile(path, want, 0o644))
			}
			got, err := os.ReadFile(path)
			require.NoError(t, err, "go test ./internal/schema -update")
			require.Equal(t, string(want), string(got), "stale: go test ./internal/schema -update")
		})
	}
}

func TestNoSchemaWithoutItsType(t *testing.T) {
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	for _, e := range entries {
		require.Contains(t, schema.Documents, e.Name(), "a schema with no type in schema.Documents")
	}
}

func TestValidate(t *testing.T) {
	tests := []struct {
		name    string
		schema  string
		doc     string
		wantErr string
	}{
		{name: "a GPU", schema: "gpus.schema.json", doc: `[{"name":"gpu0","uuid":"u","model":"m","pci_address":"p","reset_group":"p","device":"/dev/nvidia0","ready":true,"cordoned":false}]`},
		{name: "a GPU missing a field", schema: "gpus.schema.json", doc: `[{"name":"gpu0"}]`, wantErr: "required"},
		{name: "a holder with an unknown field", schema: "holders.schema.json", doc: `[{"gpu":"gpu0","on_drain":"keep","extra":1}]`, wantErr: "extra"},
		{name: "an unknown schema", schema: "nope.schema.json", doc: `{}`, wantErr: "no schema"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := schema.Validate(tt.schema, []byte(tt.doc))
			if tt.wantErr == "" {
				require.NoError(t, err)
				return
			}
			require.ErrorContains(t, err, tt.wantErr)
		})
	}
}
