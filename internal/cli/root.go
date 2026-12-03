// Package cli implements the cobra command tree.
package cli

import (
	"fmt"
	"log/slog"
	"os"
	"time"

	"github.com/spf13/cobra"

	"xboost/internal/config"
	"xboost/internal/version"
)

var (
	cfgPathFlag string
	logLevel    string
	runDirFlag  string
)

// NewRoot builds the root command.
func NewRoot() *cobra.Command {
	root := &cobra.Command{
		Use:     "xboost",
		Short:   "Xbox download accelerator (Linux port of XboxDownload)",
		Version: version.Version,
	}
	pf := root.PersistentFlags()
	pf.StringVarP(&cfgPathFlag, "config", "c", config.DefaultConfigPath, "config file path")
	pf.StringVar(&logLevel, "log-level", "", "override log level (debug|info|warn|error)")
	pf.StringVar(&runDirFlag, "run-dir", "", "runtime dir for pidfile/status (default /run, TMPDIR when not root)")
	root.AddCommand(
		newRunCmd(),
		newSpeedtestCmd(),
		newStatusCmd(),
		newRefreshCmd(),
		newExportCmd(),
		newGenConfigCmd(),
	)
	return root
}

// loadConfig loads from the persistent --config path.
func loadConfig() (*config.Config, error) {
	cfg, err := config.Load(cfgPathFlag)
	if err != nil {
		return nil, err
	}
	if logLevel != "" {
		cfg.LogLevel = logLevel
	}
	return cfg, nil
}

// parseLevel maps a config log level string to a slog.Level.
func parseLevel(level string) slog.Level {
	var lv slog.Level
	switch level {
	case "debug":
		lv = slog.LevelDebug
	case "warn":
		lv = slog.LevelWarn
	case "error":
		lv = slog.LevelError
	default:
		lv = slog.LevelInfo
	}
	return lv
}

// newLogger builds a slog logger for the CLI context.
func newLogger(level string) *slog.Logger {
	var lv slog.Level
	switch level {
	case "debug":
		lv = slog.LevelDebug
	case "warn":
		lv = slog.LevelWarn
	case "error":
		lv = slog.LevelError
	default:
		lv = slog.LevelInfo
	}
	return slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: lv}))
}

func fatalf(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "xboost: "+format+"\n", args...)
	os.Exit(1)
}

var _ = time.Now
