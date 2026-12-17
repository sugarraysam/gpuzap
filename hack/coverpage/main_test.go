package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

const (
	a1 = module + "/drain/drain.go:1.1,2.2 3 "
	a2 = module + "/drain/drain.go:3.1,4.2 1 "
	b1 = module + "/linux/cordon/cordon.go:1.1,2.2 6 "
)

func TestSummarize(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		profiles [nTiers]string
		total    counts
		packages map[string]counts
	}{
		{
			name: "tiers merged, blocks counted once",
			profiles: [nTiers]string{
				"mode: set\n" + a1 + "1\n" + a1 + "0\n",
				"mode: set\n" + b1 + "1\n",
				"mode: set\n" + a2 + "1\n",
				"mode: set\n" + a1 + "1\n" + a2 + "1\n" + b1 + "1\n" + a1 + "0\n",
			},
			total: counts{Stmts: 10, Hit: [nTiers]int{3, 6, 1, 10}},
			packages: map[string]counts{
				"drain":        {Stmts: 4, Hit: [nTiers]int{3, 0, 1, 4}},
				"linux/cordon": {Stmts: 6, Hit: [nTiers]int{0, 6, 0, 6}},
			},
		},
		{
			name:     "empty tiers",
			profiles: [nTiers]string{"mode: set\n", "mode: set\n", "mode: set\n", "mode: set\n" + b1 + "0\n"},
			total:    counts{Stmts: 6},
			packages: map[string]counts{"linux/cordon": {Stmts: 6}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			r, err := summarize(toReaders(tt.profiles))
			require.NoError(t, err)
			require.Equal(t, tt.total, r.Total)
			got := map[string]counts{}
			for _, p := range r.Packages {
				got[p.Name] = p.counts
			}
			require.Equal(t, tt.packages, got)
		})
	}
}

func toReaders(profiles [nTiers]string) [nTiers]io.Reader {
	var r [nTiers]io.Reader
	for i, p := range profiles {
		r[i] = strings.NewReader(p)
	}
	return r
}

func TestParseRejectsBadLines(t *testing.T) {
	t.Parallel()
	for _, line := range []string{"nonsense", module + "/a.go:1.1,2.2 x 1", module + "/a.go:1.1,2.2 1"} {
		t.Run(line, func(t *testing.T) {
			t.Parallel()
			_, err := parse(strings.NewReader("mode: set\n" + line + "\n"))
			require.Error(t, err)
		})
	}
}

func TestRun(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	for i, p := range [nTiers]string{"mode: set\n" + a1 + "1\n", "mode: set\n", "mode: set\n", "mode: set\n" + a1 + "1\n" + b1 + "0\n"} {
		require.NoError(t, os.WriteFile(filepath.Join(dir, tiers[i]+".out"), []byte(p), 0o600))
	}
	source := `<div id="nav"><select id="files">` +
		`<option value="file0">` + module + `/drain/drain.go (100.0%)</option>` +
		`<option value="file1">` + module + `/linux/cordon/cordon.go (0.0%)</option>`
	require.NoError(t, os.WriteFile(filepath.Join(dir, "cover.html"), []byte(source), 0o600))

	var md strings.Builder
	require.NoError(t, run(dir, "abc1234", &md))
	require.Contains(t, md.String(), "| `drain` | 3 | 100.0% | 0.0% | 0.0% | **100.0%** |")
	require.Contains(t, md.String(), "| **Total** | 9 | 33.3% | 0.0% | 0.0% | **33.3%** |")

	index, err := os.ReadFile(filepath.Join(dir, "index.html"))
	require.NoError(t, err)
	require.Contains(t, string(index), `href="cover.html#file0">drain.go</a>`)
	require.Contains(t, string(index), `href="cover.html#file1">cordon.go</a>`)
	require.Contains(t, string(index), "commit/abc1234")

	html, err := os.ReadFile(filepath.Join(dir, "cover.html"))
	require.NoError(t, err)
	require.Equal(t, 1, strings.Count(string(html), `href="index.html"`))
	require.NoError(t, run(dir, "", &md))
	html, err = os.ReadFile(filepath.Join(dir, "cover.html"))
	require.NoError(t, err)
	require.Equal(t, 1, strings.Count(string(html), `href="index.html"`), "a second run links back once")
}
