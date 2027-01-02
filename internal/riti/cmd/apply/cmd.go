// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package apply

import (
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/openriti-platform/openriti/internal/riti/auth"
	lintcmd "github.com/openriti-platform/openriti/internal/riti/cmd/lint"
	"github.com/openriti-platform/openriti/internal/riti/resources/client"
	"github.com/openriti-platform/openriti/tools/language-server/lint/parser"
)

func NewApplyCmd(f client.NewClientFunc) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "apply",
		Short: "Apply OpenRiti resources by file name or stdin",
		Long: `Apply a configuration file, directory, or standard input to create or update OpenRiti resources.

Examples:
  # Apply a namespace configuration
  riti apply -f namespace.yaml

  # Apply all YAML manifests in a directory
  riti apply -f manifests/

  # Apply resources from standard input
  cat namespace.yaml | riti apply -f -

  # Preview resources that would be created or updated without making changes
  riti apply -f namespace.yaml --dry-run

  # Apply a file without local lint preflight
  riti apply -f manifest.yaml --ignore-lint`,
		PreRunE: applyPreflight,
		RunE: func(cmd *cobra.Command, args []string) error {
			filePath, _ := cmd.Flags().GetString("file")
			dryRun, _ := cmd.Flags().GetBool("dry-run")
			cl, err := f()
			if err != nil {
				return err
			}
			return Apply(cl.(*client.Client), Params{
				FilePath: filePath,
				DryRun:   dryRun,
			})
		},
	}
	cmd.Flags().StringP("file", "f", "", "Path to the configuration file or directory to apply, or '-' to read from standard input")
	cmd.Flags().Bool("dry-run", false, "Preview client-side changes without sending requests or performing server-side validation")
	cmd.Flags().Bool("ignore-lint", false, "Skip the local lint preflight before applying resources")
	return cmd
}

func applyPreflight(cmd *cobra.Command, args []string) error {
	path, _ := cmd.Flags().GetString("file")
	ignoreLint, _ := cmd.Flags().GetBool("ignore-lint")
	if !ignoreLint && shouldLintApplyFile(path) {
		report := lintcmd.ValidateForApply(path)
		if err := report.WriteText(cmd.OutOrStdout(), cmd.ErrOrStderr()); err != nil {
			return err
		}
	}
	return auth.RequireLogin()(cmd, args)
}

func shouldLintApplyFile(path string) bool {
	if path == "" || path == "-" || strings.HasPrefix(path, "http://") || strings.HasPrefix(path, "https://") {
		return false
	}
	info, err := os.Stat(path)
	if err != nil {
		return true
	}
	if !info.Mode().IsRegular() {
		return false
	}
	// Apply also accepts inputs whose API group is inferred or handled by
	// the server. The linter preflight only covers recognized declarations.
	data, err := os.ReadFile(path)
	return err != nil || parser.HasOpenChoreoAPIVersion(data)
}
