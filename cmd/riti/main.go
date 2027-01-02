// Copyright 2025 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"fmt"
	"os"

	"github.com/spf13/cobra"

	"github.com/openriti-platform/openriti/internal/riti/cmd/config"
	"github.com/openriti-platform/openriti/internal/riti/cmd/lint"
	"github.com/openriti-platform/openriti/internal/riti/cmdutil"
	"github.com/openriti-platform/openriti/internal/riti/root"
)

func main() {
	rootCmd := root.BuildRootCmd()
	rootCmd.SilenceUsage = true
	// Errors are reported below rather than by Cobra, so that a command that has
	// already written its own diagnostic (riti lint) is not followed by a second,
	// generic one.
	rootCmd.SilenceErrors = true

	// Initialize riti execution environment
	rootCmd.PersistentPreRunE = func(cmd *cobra.Command, args []string) error {
		// Commands that work purely on local files, such as `riti lint`, need no
		// context. Without this guard EnsureContext would write a default
		// ~/.openriti/config on a machine that has never logged in, just to
		// validate a file. The check walks ancestors, because cobra hands us
		// the leaf that ran and does not inherit annotations.
		if !config.ShouldSkipContextBootstrap(cmd) {
			// Initialize default context if none exists
			if err := config.EnsureContext(); err != nil {
				return err
			}
		}

		// Apply context defaults to command flags
		return config.ApplyContextDefaults(cmd)
	}

	// Normalize the alternate help and flag spellings supported by riti lint.
	rootCmd.SetArgs(lint.NormalizeArgs(os.Args[1:]))

	if err := rootCmd.Execute(); err != nil {
		// `riti lint` reports three outcomes - 0 clean, 1 findings, 2 usage
		// error - and CI gates are built on that distinction. It has already
		// written its own diagnostic, so the status is the only thing to carry
		// out; printing the error again would append a meaningless
		// "Error: exit status 1" to real output.
		if code, deliberate := lint.ExitStatus(err); deliberate {
			os.Exit(code)
		}
		var exitErr *cmdutil.ExitCodeError
		if errors.As(err, &exitErr) {
			os.Exit(exitErr.Code)
		}
		// Every other command relies on cobra to report its failure, so
		// reproduce the same line on the same stream.
		fmt.Fprintf(rootCmd.ErrOrStderr(), "Error: %v\n", err)
		os.Exit(1)
	}
}
