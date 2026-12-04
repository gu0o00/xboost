package cli

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"syscall"

	"github.com/spf13/cobra"

	"xboost/internal/app"
	"xboost/internal/webui"
)

func newRunCmd() *cobra.Command {
	var advertiseIP string
	var noDNS, noHTTP, enableWeb bool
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
			var output = os.Stderr
			if cfg.LogFile != "" {
				f, err := os.OpenFile(cfg.LogFile, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
				if err != nil {
					return err
				}
				defer f.Close()
				output = f
			}
			level := parseLevel(cfg.LogLevel)
			var handler slog.Handler = slog.NewTextHandler(output, &slog.HandlerOptions{Level: level})
			var logs *webui.LogBuffer
			if enableWeb {
				logs = webui.NewLogBuffer(1000)
				handler = logs.Wrap(handler, level)
			}
			log := slog.New(handler)
			var listener net.Listener
			var authority string
			if enableWeb {
				var addr string
				addr, authority, err = prepareWeb(cfg.Web, cfgPathFlag)
				if err != nil {
					return err
				}
				listener, err = net.Listen("tcp4", addr)
				if err != nil {
					return fmt.Errorf("listen for WebUI: %w", err)
				}
				defer listener.Close()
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

			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()

			hup := make(chan os.Signal, 1)
			signal.Notify(hup, syscall.SIGHUP)
			defer signal.Stop(hup)
			go func() {
				for {
					select {
					case <-ctx.Done():
						return
					case <-hup:
						if err := a.Reload(); err != nil {
							log.Error("reload failed, keeping previous config", "err", err)
						}
					}
				}
			}()

			if !enableWeb {
				return a.Run(ctx, runDir)
			}
			lan := cfg.Web.Bind == "0.0.0.0"
			if lan {
				warnWebExposure(ctx, log, output)
			}
			log.Info("WebUI enabled", "address", authority)
			web := webui.New(a, authority, cfg.Web.Password, lan)
			web.RegisterLogs(logs)
			web.RegisterSettings()
			web.RegisterServices()
			return runWithWeb(ctx, func(ctx context.Context) error { return a.Run(ctx, runDir) }, func(ctx context.Context) error {
				web.RegisterSpeedtests(ctx, cfg.DataDir)
				web.RegisterIPRefresh(ctx, cfg.DataDir)
				return web.Serve(ctx, listener)
			})
		},
	}
	cmd.Flags().StringVar(&advertiseIP, "advertise-ip", "", "local IP advertised for redirect domains (auto-detected by default)")
	cmd.Flags().BoolVar(&noDNS, "no-dns", false, "disable the DNS service")
	cmd.Flags().BoolVar(&noHTTP, "no-http", false, "disable the HTTP redirect service")
	cmd.Flags().BoolVar(&enableWeb, "web", false, "enable the HTTP management interface")
	return cmd
}
