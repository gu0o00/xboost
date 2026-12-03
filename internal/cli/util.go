package cli

import (
	"fmt"
	"os"
	"path/filepath"
)

// writeFileIfAbsent writes content to path, refusing to overwrite.
func writeFileIfAbsent(path, content string) error {
	if _, err := os.Stat(path); err == nil {
		return fmt.Errorf("%s already exists", path)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(content), 0o644)
}
