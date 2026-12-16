//go:build e2e

package driver

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/sugarraysam/gpuzap/e2e/internal/lib/gpuzap"
)

func TestDiscoverJSON(t *testing.T) {
	t.Run("get gpus --json lists what the table does", func(t *testing.T) {
		var gpus []struct {
			Name       string `json:"name"`
			UUID       string `json:"uuid"`
			PCIAddress string `json:"pci_address"`
			Ready      bool   `json:"ready"`
			Cordoned   bool   `json:"cordoned"`
		}
		gpuzap.JSON(t, &gpus, "get", "gpus")
		rows := gpuzap.Rows(t, gpuzap.MustRun(t, "get", "gpus"))
		require.Len(t, gpus, len(rows))
		for i, row := range rows {
			require.Equal(t, row["NAME"], gpus[i].Name)
			require.Equal(t, row["PCI ADDRESS"], gpus[i].PCIAddress)
			require.True(t, strings.HasPrefix(gpus[i].UUID, "GPU-"), gpus[i].UUID)
			require.Equal(t, strings.HasPrefix(row["STATUS"], "Ready"), gpus[i].Ready)
			require.Equal(t, strings.Contains(row["STATUS"], "Cordoned"), gpus[i].Cordoned)
		}
	})

	t.Run("get host --json names the driver", func(t *testing.T) {
		var host struct {
			Kernel string `json:"kernel"`
			Driver struct {
				Name    string `json:"name"`
				Version string `json:"version"`
			} `json:"driver"`
		}
		gpuzap.JSON(t, &host, "get", "host")
		require.NotEmpty(t, host.Kernel)
		require.Equal(t, "nvidia", host.Driver.Name)
		require.NotEmpty(t, host.Driver.Version)
	})
}
