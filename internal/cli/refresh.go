package cli

import (
	"fmt"

	"github.com/spf13/cobra"

	"xboost/internal/ipdata"
)

func newRefreshCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "refresh",
		Short: "Download fresh IP lists from the mirrors into data_dir/IP/",
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := loadConfig()
			if err != nil {
				return err
			}
			return ipdata.Refresh(cmd.Context(), cfg.DataDir, func(event ipdata.RefreshEvent) {
				if !event.Done {
					return
				}
				if event.Updated {
					fmt.Printf("refreshed %s\n", event.File)
				} else {
					fmt.Printf("FAILED  %s (keeping existing)\n", event.File)
				}
			})
		},
	}
}
