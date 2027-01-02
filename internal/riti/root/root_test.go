// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package root

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/openriti-platform/openriti/internal/riti/cmd/config"
)

func TestBuildRootCmd_Metadata(t *testing.T) {
	cmd := BuildRootCmd()
	assert.Equal(t, "riti", cmd.Use)
	assert.Equal(t, "OpenRiti CLI", cmd.Short)
	assert.NotEmpty(t, cmd.Long)
}

func TestBuildRootCmd_Subcommands(t *testing.T) {
	cmd := BuildRootCmd()

	expected := []string{
		"apply",
		"export",
		"login",
		"logout",
		"config",
		"version",
		"componentrelease",
		"resourcerelease",
		"endpointrelease",
		"projectrelease",
		"resourcereleasebinding",
		"endpointreleasebinding",
		"projectreleasebinding",
		"releasebinding",
		"namespace",
		"project",
		"component",
		"resource",
		"endpoint",
		"environment",
		"dataplane",
		"workflowplane",
		"observabilityplane",
		"componenttype",
		"resourcetype",
		"endpointtype",
		"projecttype",
		"clustercomponenttype",
		"clusterresourcetype",
		"clusterendpointtype",
		"clusterprojecttype",
		"clusterdataplane",
		"clusterobservabilityplane",
		"clusterworkflowplane",
		"trait",
		"clustertrait",
		"clusterworkflow",
		"clusterauthzrole",
		"clusterauthzrolebinding",
		"authzrole",
		"authzrolebinding",
		"workflow",
		"workflowrun",
		"secretreference",
		"secret",
		"workload",
		"deploymentpipeline",
		"observabilityalertsnotificationchannel",
		"auditlogs",
		"remote",
		// The linter is a subtree of riti rather than a binary of its own, and it
		// runs fully offline, so it needs no context bootstrap.
		"lint",
		"linter",
		"lsp",
	}

	commands := cmd.Commands()
	names := make([]string, len(commands))
	for i, c := range commands {
		names[i] = c.Name()
	}

	for _, name := range expected {
		assert.Contains(t, names, name, "missing subcommand: %s", name)
	}
	assert.Len(t, commands, len(expected), "unexpected number of subcommands")
}

func TestBuildRootCmd_HelpDoesNotError(t *testing.T) {
	cmd := BuildRootCmd()
	var output bytes.Buffer
	cmd.SetOut(&output)
	cmd.SetArgs([]string{"--help"})
	err := cmd.Execute()
	require.NoError(t, err)
	assert.Contains(t, output.String(), "Validate OpenRiti resources")
}

func TestBuildRootCmd_ContextBootstrapPolicy(t *testing.T) {
	for _, tc := range []struct {
		args []string
		skip bool
	}{
		{[]string{"linter"}, true},
		{[]string{"linter", "--version"}, true},
		{[]string{"lint"}, true},
		{[]string{"lint", "template"}, true},
		{[]string{"version"}, false},
		{[]string{"version", "--templates"}, true},
		{[]string{"version", "--templates=true"}, true},
		{[]string{"version", "--templates=false"}, false},
		{[]string{"apply"}, false},
		{[]string{"component"}, false},
	} {
		cmd, remaining, err := BuildRootCmd().Find(tc.args)
		require.NoError(t, err)
		require.NoError(t, cmd.ParseFlags(remaining))
		require.Equal(t, tc.skip, config.ShouldSkipContextBootstrap(cmd), "%v", tc.args)
	}
}
