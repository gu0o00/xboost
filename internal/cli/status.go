package cli

import (
	"encoding/json"
	"fmt"
	"os"

	"github.com/spf13/cobra"
)

func newStatusCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "status",
		Short: "Show the running service status (heartbeat file)",
		RunE: func(cmd *cobra.Command, args []string) error {
			runDir := runDirFlag
			if runDir == "" {
				runDir = "/run"
				if os.Geteuid() != 0 {
					runDir = os.TempDir()
				}
			}
			path := runDir + "/xboost.status.json"
			data, err := os.ReadFile(path)
			if err != nil {
				return fmt.Errorf("no running service (missing %s): %w", path, err)
			}
			var pretty any
			if err := json.Unmarshal(data, &pretty); err != nil {
				return err
			}
			out, _ := json.MarshalIndent(pretty, "", "  ")
			fmt.Println(string(out))
			return nil
		},
	}
	return cmd
}
