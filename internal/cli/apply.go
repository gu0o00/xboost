package cli

import (
	"fmt"
	"os"
	"strconv"
	"syscall"

	"xboost/internal/config"
)

// signalDaemon sends SIGHUP to the running daemon (pidfile in run dir).
func signalDaemon() error {
	runDir := runDirFlag
	if runDir == "" {
		runDir = "/run"
		if os.Geteuid() != 0 {
			runDir = os.TempDir()
		}
	}
	data, err := os.ReadFile(runDir + "/xboost.pid")
	if err != nil {
		return nil // not running; nothing to signal
	}
	pid, err := strconv.Atoi(string(trimNewline(string(data))))
	if err != nil {
		return nil
	}
	if err := syscall.Kill(pid, syscall.SIGHUP); err != nil {
		return fmt.Errorf("signal pid %d: %w", pid, err)
	}
	fmt.Fprintf(os.Stderr, "signaled running daemon (pid %d) to reload\n", pid)
	return nil
}

func trimNewline(s string) string {
	for len(s) > 0 && (s[len(s)-1] == '\n' || s[len(s)-1] == ' ') {
		s = s[:len(s)-1]
	}
	return s
}

// applyIP writes the chosen IP into the config file for a service key and
// signals the daemon.
func applyIP(cfg *config.Config, cfgPath, service, ip string) error {
	loaded, err := config.Load(cfgPath)
	if err != nil {
		return err
	}
	if loaded.ServiceIPs == nil {
		loaded.ServiceIPs = map[string]string{}
	}
	loaded.ServiceIPs[service] = ip
	if err := loaded.Save(cfgPath); err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "wrote %s = %s to %s\n", service, ip, cfgPath)
	return signalDaemon()
}
