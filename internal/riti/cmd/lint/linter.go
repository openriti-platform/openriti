// Copyright 2027 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package lint

import (
	"encoding/json"

	"github.com/spf13/cobra"

	"github.com/openriti-platform/openriti/internal/riti/cmd/config"
	"github.com/openriti-platform/openriti/internal/version"
	"github.com/openriti-platform/openriti/tools/language-server/templates"
)

// NewLinterCmd builds the configuration-independent embedded asset inventory command.
func NewLinterCmd() *cobra.Command {
	var showVersion bool
	cmd := &cobra.Command{
		Use:         "linter",
		Short:       "Show embedded linter assets",
		Annotations: map[string]string{config.SkipContextBootstrapAnnotation: ""},
		Args:        cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if !showVersion {
				return cmd.Help()
			}
			inventory, err := templates.CurrentEmbeddedInventory(version.Get().Version)
			if err != nil {
				return err
			}
			return json.NewEncoder(cmd.OutOrStdout()).Encode(inventory)
		},
	}
	cmd.Flags().BoolVar(&showVersion, "version", false, "Print the binary version and matching embedded YAML and CEL asset inventory as JSON")
	return cmd
}
