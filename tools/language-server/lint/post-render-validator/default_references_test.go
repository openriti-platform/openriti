// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package postrendervalidator

import (
	"strings"
	"testing"
)

func TestDefaultOptionalRenderingReferences(t *testing.T) {
	for _, kind := range []string{"Environment", "DataPlane", "ClusterDataPlane"} {
		for _, exists := range []bool{false, true} {
			name := kind + "/missing"
			if exists {
				name = kind + "/existing"
			}
			t.Run(name, func(t *testing.T) {
				files := map[string]string{
					"type.yaml":      componentTypeYAML("ComponentType", "database"),
					"component.yaml": componentYAML("app", "ComponentType", "deployment/database"),
					"workload.yaml":  workloadYAML("app", "postgres:16-alpine"),
					"binding.yaml":   releaseBindingYAML("binding", "app"),
				}
				environment := "dev"
				if kind == "Environment" {
					environment = "default"
					files["binding.yaml"] = strings.Replace(files["binding.yaml"], "environment: dev", "environment: default", 1)
					if exists {
						files["environment.yaml"] = "apiVersion: openchoreo.dev/v1alpha1\nkind: Environment\nmetadata: {name: default, namespace: default}\nspec: {}\n"
					}
				} else {
					files["environment.yaml"] = environmentYAML(kind, "default")
					if exists {
						files["dataplane.yaml"] = dataPlaneYAML(kind, "default")
					}
				}
				_, paths := writeProject(t, files)
				var sources []SourceDocument
				for _, source := range loadFiles(paths) {
					sources = append(sources, SourceDocument{Path: source.file, Document: source.doc})
				}
				// Inspect selection before the renderer supplies any local defaults.
				docs := workspaceDocuments(sources)
				index, _ := buildProjectIndex(docs)
				component := index.components[0]
				target, err := selectTemplateTarget(index, component, environment)
				if err != nil {
					t.Fatal(err)
				}
				_, bundle, err := buildWorkspaceBundle(index, component, target)
				if err != nil {
					t.Fatal(err)
				}
				if exists {
					if kind == "Environment" {
						if bundle.Environment == nil || bundle.Environment.Name != "default" {
							t.Fatal("existing Environment was ignored")
						}
					} else if bundle.DataPlane == nil || bundle.DataPlane.Name != "default" {
						t.Fatal("existing DataPlane was ignored")
					}
				}
				manifests, findings, err := RenderWorkspaceTemplates(t.Context(), sources, TemplateScope{Environment: environment})
				if err != nil || len(manifests) == 0 || len(findings) != 0 {
					t.Fatalf("render failed: %v, %+v, %+v", err, manifests, findings)
				}
				if findings := ValidateWorkspace(t.Context(), sources); len(findings) != 0 {
					t.Fatalf("workspace validation: %+v", findings)
				}
				if findings := ValidateFiles(t.Context(), paths); len(findings) != 0 {
					t.Fatalf("file validation: %+v", findings)
				}
			})
		}
	}
}

func TestDefaultRequiredRenderingDefinitions(t *testing.T) {
	for _, kind := range []string{"ComponentType", "ClusterComponentType", "Trait", "ClusterTrait"} {
		t.Run(kind, func(t *testing.T) {
			component := componentYAML("app", "ComponentType", "deployment/database")
			if strings.Contains(kind, "ComponentType") {
				component = componentYAML("app", kind, "default")
			} else {
				component = componentYAML("app", "ComponentType", "deployment/database", kind+":default")
			}
			_, paths := writeProject(t, map[string]string{
				"type.yaml":      componentTypeYAML("ComponentType", "database"),
				"component.yaml": component,
				"workload.yaml":  workloadYAML("app", "postgres:16-alpine"),
			})
			var sources []SourceDocument
			for _, source := range loadFiles(paths) {
				sources = append(sources, SourceDocument{Path: source.file, Document: source.doc})
			}
			want := "cannot render: required " + kind + " definition \"default\" is unavailable"
			manifests, findings, err := RenderWorkspaceTemplates(t.Context(), sources, TemplateScope{})
			if err == nil || !strings.Contains(err.Error(), want) || len(manifests) != 0 || len(findings) != 0 {
				t.Fatalf("missing required definition must block rendering: %v, %+v, %+v", err, manifests, findings)
			}
			for _, findings := range [][]Finding{ValidateWorkspace(t.Context(), sources), ValidateFiles(t.Context(), paths)} {
				found := false
				for _, f := range findings {
					if f.Code == "post-render-error" && strings.Contains(f.Message, want) {
						found = true
					}
				}
				if !found {
					t.Fatalf("rendering failure suppressed: %+v", findings)
				}
			}
		})
	}
}
