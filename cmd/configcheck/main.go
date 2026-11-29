// Command configcheck validates the loaded local configuration before any
// process starts. It never prints configured values, so it is safe to use in
// a terminal, CI log, or support checklist.
package main

import (
	"fmt"
	"os"

	"github.com/zhoujianlin/DeviceCopilot/internal/platform/config"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintf(os.Stderr, "configuration is invalid: %v\n", err)
		os.Exit(1)
	}
	if err := cfg.ValidateForAPI(); err != nil {
		fmt.Fprintf(os.Stderr, "API configuration is invalid: %v\n", err)
		os.Exit(1)
	}
	if err := cfg.ValidateForWorker(); err != nil {
		fmt.Fprintf(os.Stderr, "worker configuration is invalid: %v\n", err)
		os.Exit(1)
	}
	fmt.Println("configuration is valid")
}
