// Copyright 2025 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"os"

	"github.com/spf13/cobra"

	"github.com/openriti-platform/openriti/internal/riti/cmd/config"
	"github.com/openriti-platform/openriti/internal/riti/cmdutil"
	"github.com/openriti-platform/openriti/internal/riti/root"
)

func main() {
	rootCmd := root.BuildRootCmd()
	rootCmd.SilenceUsage = true

	// Initialize riti execution environment
	rootCmd.PersistentPreRunE = func(cmd *cobra.Command, args []string) error {
		// Initialize default context if none exists
		if err := config.EnsureContext(); err != nil {
			return err
		}

		// Apply context defaults to command flags
		return config.ApplyContextDefaults(cmd)
	}

	if err := rootCmd.Execute(); err != nil {
		var exitErr *cmdutil.ExitCodeError
		if errors.As(err, &exitErr) {
			os.Exit(exitErr.Code)
		}
		os.Exit(1)
	}
}
