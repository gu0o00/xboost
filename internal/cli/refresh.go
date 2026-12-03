package cli

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"

	"xboost/internal/ipdata"
)

// mirrors of the original's IP-list download URLs (UpdateService.cs:883,900)
var ipMirrors = []string{
	"https://raw.githubusercontent.com/skydevil88/XboxDownload/refs/heads/master/IP/",
	"https://testingcf.jsdelivr.net/gh/skydevil88/XboxDownload@master/IP/",
}

func newRefreshCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "refresh",
		Short: "Download fresh IP lists from the mirrors into data_dir/IP/",
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := loadConfig()
			if err != nil {
				return err
			}
			dir := filepath.Join(cfg.DataDir, "IP")
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return err
			}
			ok, fail := 0, 0
			for _, name := range ipdata.Available() {
				file := "IP." + name + ".txt"
				downloaded := false
				for _, mirror := range ipMirrors {
					data, derr := httpGet(mirror + file)
					if derr != nil {
						continue
					}
					if _, perr := ipdata.Parse(name, data); perr != nil {
						continue
					}
					tmp := filepath.Join(dir, file+".tmp")
					if werr := os.WriteFile(tmp, data, 0o644); werr != nil {
						continue
					}
					if rerr := os.Rename(tmp, filepath.Join(dir, file)); rerr != nil {
						continue
					}
					downloaded = true
					break
				}
				if downloaded {
					ok++
					fmt.Printf("refreshed %s\n", file)
				} else {
					fail++
					fmt.Printf("FAILED  %s (keeping existing)\n", file)
				}
			}
			if ok == 0 {
				return fmt.Errorf("no lists refreshed (%d failed)", fail)
			}
			return nil
		},
	}
	return cmd
}
