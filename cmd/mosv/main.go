// Package main provides the entry point for the mosv CLI tool.
package main

import (
	"os"

	"github.com/openshift-online/managed-openshift-static-validator/internal/cli"
)

func main() {
	if err := cli.RootCmd.Execute(); err != nil {
		os.Exit(1)
	}
}
