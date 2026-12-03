package cli

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/spf13/cobra"

	"xboost/internal/app"
)

var (
	advertiseIP string
	noDNS       bool
	noHTTP      bool
)

func newRunCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "run",
		Short: "Run the DNS + HTTP redirect service in the foreground",
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := loadConfig()
			if err != nil {
				return err
			}
			if noDNS {
				cfg.DNSEnabled = false
			}
			if noHTTP {
				cfg.HTTPEnabled = false
			}
			var log *slog.Logger
			if cfg.LogFile != "" {
				f, ferr := os.OpenFile(cfg.LogFile, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
				if ferr != nil {
					return ferr
				}
				defer f.Close()
				log = slog.New(slog.NewTextHandler(f, &slog.HandlerOptions{Level: parseLevel(cfg.LogLevel)}))
			} else {
				log = newLogger(cfg.LogLevel)
			}
			runDir := runDirFlag
			if runDir == "" {
				runDir = "/run"
				if os.Geteuid() != 0 {
					runDir = os.TempDir()
				}
			}
			a, err := app.New(cfgPathFlag, cfg, log, advertiseIP)
			if err != nil {
				return err
			}

			ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
			defer stop()

			// SIGHUP = hot reload
			hup := make(chan os.Signal, 1)
			signal.Notify(hup, syscall.SIGHUP)
			go func() {
				for range hup {
					if err := a.Reload(); err != nil {
						log.Error("reload failed, keeping previous config", "err", err)
					}
				}
			}()

			return a.Run(ctx, runDir)
		},
	}
	cmd.Flags().StringVar(&advertiseIP, "advertise-ip", "", "local IP advertised for redirect domains (auto-detected by default)")
	cmd.Flags().BoolVar(&noDNS, "no-dns", false, "disable the DNS service")
	cmd.Flags().BoolVar(&noHTTP, "no-http", false, "disable the HTTP redirect service")
	return cmd
}
