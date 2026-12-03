// xboost: Xbox download accelerator for Linux (Go port of XboxDownload).
package main

import (
	"os"

	"xboost/internal/cli"
)

func main() {
	if err := cli.NewRoot().Execute(); err != nil {
		os.Exit(1)
	}
}
