// Copyright 2026 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package postrendervalidator

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/openriti-platform/openriti/tools/language-server/lint/parser"
)

func TestWorkspaceValidatesIndependentComponents(t *testing.T) {
	sources := make([]SourceDocument, 0, 2)
	for _, name := range []string{"first", "second"} {
		text := "apiVersion: openchoreo.dev/v1alpha1\nkind: Component\nmetadata:\n  name: " + name + "\nspec:\n  componentType:\n    kind: ComponentType\n    name: missing\n"
		docs, err := parser.ParseYAML([]byte(text))
		if err != nil {
			t.Fatal(err)
		}
		sources = append(sources, SourceDocument{Path: name + ".yaml", Document: docs[0]})
	}
	got := ValidateWorkspace(context.Background(), sources)
	if len(got) != 2 {
		t.Fatalf("both independent failures must be reported: %+v", got)
	}
	for _, f := range got {
		if !strings.Contains(f.Message, "not found") {
			t.Fatalf("unexpected: %+v", f)
		}
	}
}

func TestWorkspaceValidatesEveryReleaseBinding(t *testing.T) {
	text := `apiVersion: openchoreo.dev/v1alpha1
kind: ComponentType
metadata: {name: web, namespace: default}
spec:
  workloadType: deployment
  resources:
    - id: config
      template:
        apiVersion: v1
        kind: ConfigMap
        metadata: {name: '${metadata.name}'}
        data: {purpose: test}
---
apiVersion: openchoreo.dev/v1alpha1
kind: Component
metadata: {name: app, namespace: default}
spec:
  owner: {projectName: demo}
  componentType: {kind: ComponentType, name: deployment/web}
---
apiVersion: openchoreo.dev/v1alpha1
kind: Workload
metadata: {name: workload, namespace: default}
spec:
  owner: {projectName: demo, componentName: app}
  container: {image: 'busybox:1.36'}
---
apiVersion: openchoreo.dev/v1alpha1
kind: ReleaseBinding
metadata: {name: first, namespace: default}
spec:
  owner: {projectName: demo, componentName: app}
  environment: development
---
apiVersion: openchoreo.dev/v1alpha1
kind: ReleaseBinding
metadata: {name: second, namespace: default}
spec:
  owner: {projectName: demo, componentName: app}
  environment: missing
---
apiVersion: openchoreo.dev/v1alpha1
kind: Environment
metadata: {name: development, namespace: default}
spec: {}
`
	docs, err := parser.ParseYAML([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	sources := make([]SourceDocument, 0, 2)
	for _, d := range docs {
		sources = append(sources, SourceDocument{Path: "project.yaml", Document: d})
	}
	got := ValidateWorkspace(context.Background(), sources)
	if len(got) != 1 || !strings.Contains(got[0].Message, "missing") || strings.Contains(got[0].Message, "multiple ReleaseBindings") {
		t.Fatalf("each binding must be processed independently: %+v", got)
	}
}

func TestTemplateDependencyErrorLocations(t *testing.T) {
	for _, tc := range []struct {
		name, kind, wantMessage, wantPath string
		planes                            int
		environments                      int
	}{
		{"missing cluster data plane", "ClusterDataPlane", `Environment staging references ClusterDataPlane "missing-plane", but it was not found`, "staging.yaml", 0, 1},
		{"ambiguous cluster data plane", "ClusterDataPlane", `multiple ClusterDataPlanes named "default"`, "staging.yaml", 2, 1},
		{"missing data plane", "DataPlane", `Environment staging references DataPlane "missing-plane", but it was not found`, "staging.yaml", 0, 1},
		{"ambiguous data plane", "DataPlane", `multiple DataPlanes named "default"`, "staging.yaml", 2, 1},
		{"missing environment", "ClusterDataPlane", `references Environment "staging", but it was not found`, "release-binding.yaml", 0, 0},
		{"ambiguous environment", "ClusterDataPlane", `multiple Environments named "staging"`, "release-binding.yaml", 0, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var sources []SourceDocument
			add := func(path, text string) {
				t.Helper()
				docs, err := parser.ParseYAML([]byte(text))
				if err != nil {
					t.Fatal(err)
				}
				for _, doc := range docs {
					sources = append(sources, SourceDocument{Path: path, Document: doc})
				}
			}
			add("component-type.yaml", componentTypeYAML("ComponentType", "database"))
			add("component.yaml", componentYAML("app", "ComponentType", "deployment/database"))
			add("workload.yaml", workloadYAML("app", "postgres:16-alpine"))
			add("release-binding.yaml", strings.Replace(releaseBindingYAML("app-staging", "app"), "environment: dev", "environment: staging", 1))
			for i := 0; i < tc.environments; i++ {
				path := "staging.yaml"
				if i > 0 {
					path = "duplicate-staging.yaml"
				}
				plane := "default"
				if tc.planes == 0 {
					plane = "missing-plane"
				}
				add(path, strings.Replace(environmentYAML(tc.kind, plane), "name: dev", "name: staging", 1))
			}
			for i := 0; i < tc.planes; i++ {
				add(fmt.Sprintf("plane-%d.yaml", i), dataPlaneYAML(tc.kind, "default"))
			}
			manifests, findings, err := RenderWorkspaceTemplates(t.Context(), sources, TemplateScope{Environment: "staging"})
			if err == nil || len(manifests) != 0 || len(findings) != 0 {
				t.Fatalf("expected atomic dependency failure, got %v, %+v, %+v", err, manifests, findings)
			}
			var located *locatedError
			if !errors.As(err, &located) {
				t.Fatalf("source metadata was discarded: %v", err)
			}
			line := 7
			if tc.wantPath == "release-binding.yaml" {
				line = 10
			}
			prefix := fmt.Sprintf("%s:%d:3: ", tc.wantPath, line)
			if !strings.HasPrefix(err.Error(), prefix) || !strings.Contains(err.Error(), tc.wantMessage) {
				t.Fatalf("expected %q and %q, got %v", prefix, tc.wantMessage, err)
			}
		})
	}
}

func TestTemplateSourceErrorFallbackAndWrapping(t *testing.T) {
	cause := errors.New("dependency failure")
	for _, tc := range []struct {
		name   string
		err    error
		prefix string
	}{
		{"unlocated", cause, "component.yaml: "},
		{"located", &locatedError{path: "staging.yaml", line: 12, column: 3, err: cause}, "staging.yaml:12:3: "},
		{"nested", fmt.Errorf("selection failed: %w", &locatedError{path: "staging.yaml", line: 12, column: 3, err: cause}), "staging.yaml:12:3: "},
		{"path only", &locatedError{path: "environment.yaml", err: cause}, "environment.yaml: "},
		{"line only", &locatedError{path: "environment.yaml", line: 12, err: cause}, "environment.yaml:12: "},
		{"missing path", &locatedError{err: cause}, "component.yaml: "},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := templateSourceError("component.yaml", tc.err)
			if !strings.HasPrefix(got.Error(), tc.prefix) || !strings.HasSuffix(got.Error(), tc.err.Error()) || !errors.Is(got, cause) {
				t.Fatalf("unexpected location or error chain: %v", got)
			}
		})
	}
}
