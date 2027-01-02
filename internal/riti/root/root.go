// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package root

import (
	"github.com/spf13/cobra"

	"github.com/openriti-platform/openriti/internal/riti/cmd/apply"
	"github.com/openriti-platform/openriti/internal/riti/cmd/auditlogs"
	"github.com/openriti-platform/openriti/internal/riti/cmd/authzrole"
	"github.com/openriti-platform/openriti/internal/riti/cmd/authzrolebinding"
	"github.com/openriti-platform/openriti/internal/riti/cmd/clusterauthzrole"
	"github.com/openriti-platform/openriti/internal/riti/cmd/clusterauthzrolebinding"
	"github.com/openriti-platform/openriti/internal/riti/cmd/clustercomponenttype"
	"github.com/openriti-platform/openriti/internal/riti/cmd/clusterdataplane"
	"github.com/openriti-platform/openriti/internal/riti/cmd/clusterendpointtype"
	"github.com/openriti-platform/openriti/internal/riti/cmd/clusterobservabilityplane"
	"github.com/openriti-platform/openriti/internal/riti/cmd/clusterprojecttype"
	"github.com/openriti-platform/openriti/internal/riti/cmd/clusterresourcetype"
	"github.com/openriti-platform/openriti/internal/riti/cmd/clustertrait"
	"github.com/openriti-platform/openriti/internal/riti/cmd/clusterworkflow"
	"github.com/openriti-platform/openriti/internal/riti/cmd/clusterworkflowplane"
	"github.com/openriti-platform/openriti/internal/riti/cmd/component"
	"github.com/openriti-platform/openriti/internal/riti/cmd/componentrelease"
	"github.com/openriti-platform/openriti/internal/riti/cmd/componenttype"
	"github.com/openriti-platform/openriti/internal/riti/cmd/config"
	"github.com/openriti-platform/openriti/internal/riti/cmd/dataplane"
	"github.com/openriti-platform/openriti/internal/riti/cmd/deploymentpipeline"
	"github.com/openriti-platform/openriti/internal/riti/cmd/endpoint"
	"github.com/openriti-platform/openriti/internal/riti/cmd/endpointrelease"
	"github.com/openriti-platform/openriti/internal/riti/cmd/endpointreleasebinding"
	"github.com/openriti-platform/openriti/internal/riti/cmd/endpointtype"
	"github.com/openriti-platform/openriti/internal/riti/cmd/environment"
	"github.com/openriti-platform/openriti/internal/riti/cmd/export"
	"github.com/openriti-platform/openriti/internal/riti/cmd/lint"
	"github.com/openriti-platform/openriti/internal/riti/cmd/login"
	"github.com/openriti-platform/openriti/internal/riti/cmd/logout"
	"github.com/openriti-platform/openriti/internal/riti/cmd/lsp"
	"github.com/openriti-platform/openriti/internal/riti/cmd/namespace"
	"github.com/openriti-platform/openriti/internal/riti/cmd/observabilityalertsnotificationchannel"
	"github.com/openriti-platform/openriti/internal/riti/cmd/observabilityplane"
	"github.com/openriti-platform/openriti/internal/riti/cmd/project"
	"github.com/openriti-platform/openriti/internal/riti/cmd/projectrelease"
	"github.com/openriti-platform/openriti/internal/riti/cmd/projectreleasebinding"
	"github.com/openriti-platform/openriti/internal/riti/cmd/projecttype"
	"github.com/openriti-platform/openriti/internal/riti/cmd/releasebinding"
	"github.com/openriti-platform/openriti/internal/riti/cmd/remote"
	"github.com/openriti-platform/openriti/internal/riti/cmd/resource"
	"github.com/openriti-platform/openriti/internal/riti/cmd/resourcerelease"
	"github.com/openriti-platform/openriti/internal/riti/cmd/resourcereleasebinding"
	"github.com/openriti-platform/openriti/internal/riti/cmd/resourcetype"
	"github.com/openriti-platform/openriti/internal/riti/cmd/secret"
	"github.com/openriti-platform/openriti/internal/riti/cmd/secretreference"
	"github.com/openriti-platform/openriti/internal/riti/cmd/trait"
	"github.com/openriti-platform/openriti/internal/riti/cmd/version"
	"github.com/openriti-platform/openriti/internal/riti/cmd/workflow"
	"github.com/openriti-platform/openriti/internal/riti/cmd/workflowplane"
	"github.com/openriti-platform/openriti/internal/riti/cmd/workflowrun"
	"github.com/openriti-platform/openriti/internal/riti/cmd/workload"
	"github.com/openriti-platform/openriti/internal/riti/resources/client"
)

// BuildRootCmd assembles the root command with all subcommands.
func BuildRootCmd() *cobra.Command {
	rootCmd := &cobra.Command{
		Use:   "riti",
		Short: "OpenRiti CLI",
		Long:  "riti is the command-line interface for OpenRiti.",
	}

	f := client.NewClientFunc(func() (client.Interface, error) {
		return client.NewClient()
	})

	rootCmd.AddCommand(
		apply.NewApplyCmd(f),
		export.NewExportCmd(f),
		login.NewLoginCmd(),
		logout.NewLogoutCmd(),
		config.NewConfigCmd(),
		lint.NewLintCmd(),
		lint.NewLinterCmd(),
		lsp.NewLSPCmd(),
		version.NewVersionCmd(),
		componentrelease.NewComponentReleaseCmd(f),
		resourcerelease.NewResourceReleaseCmd(f),
		endpointrelease.NewEndpointReleaseCmd(f),
		projectrelease.NewProjectReleaseCmd(f),
		resourcereleasebinding.NewResourceReleaseBindingCmd(f),
		endpointreleasebinding.NewEndpointReleaseBindingCmd(f),
		projectreleasebinding.NewProjectReleaseBindingCmd(f),
		releasebinding.NewReleaseBindingCmd(f),
		namespace.NewNamespaceCmd(f),
		project.NewProjectCmd(f),
		component.NewComponentCmd(f),
		resource.NewResourceCmd(f),
		endpoint.NewEndpointCmd(f),
		environment.NewEnvironmentCmd(f),
		dataplane.NewDataPlaneCmd(f),
		workflowplane.NewWorkflowPlaneCmd(f),
		observabilityplane.NewObservabilityPlaneCmd(f),
		componenttype.NewComponentTypeCmd(f),
		resourcetype.NewResourceTypeCmd(f),
		endpointtype.NewEndpointTypeCmd(f),
		projecttype.NewProjectTypeCmd(f),
		clustercomponenttype.NewClusterComponentTypeCmd(f),
		clusterresourcetype.NewClusterResourceTypeCmd(f),
		clusterendpointtype.NewClusterEndpointTypeCmd(f),
		clusterprojecttype.NewClusterProjectTypeCmd(f),
		clusterdataplane.NewClusterDataPlaneCmd(f),
		clusterobservabilityplane.NewClusterObservabilityPlaneCmd(f),
		clusterworkflowplane.NewClusterWorkflowPlaneCmd(f),
		trait.NewTraitCmd(f),
		clustertrait.NewClusterTraitCmd(f),
		clusterworkflow.NewClusterWorkflowCmd(f),
		clusterauthzrole.NewClusterAuthzRoleCmd(f),
		clusterauthzrolebinding.NewClusterAuthzRoleBindingCmd(f),
		authzrole.NewAuthzRoleCmd(f),
		authzrolebinding.NewAuthzRoleBindingCmd(f),
		workflow.NewWorkflowCmd(f),
		workflowrun.NewWorkflowRunCmd(f),
		secretreference.NewSecretReferenceCmd(f),
		secret.NewSecretCmd(f),
		workload.NewWorkloadCmd(f),
		deploymentpipeline.NewDeploymentPipelineCmd(f),
		observabilityalertsnotificationchannel.NewObservabilityAlertsNotificationChannelCmd(f),
		auditlogs.NewAuditLogsCmd(f),
		remote.NewRemoteCmd(),
	)

	return rootCmd
}
