// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package lsp

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	protocol "github.com/tliron/glsp/protocol_3_16"
)

func defaultReferenceSource(api, kind, name string) string {
	resource, field := "Component", "componentType"
	if strings.Contains(kind, "ProjectType") {
		resource, field = "Project", "type"
	}
	if strings.Contains(kind, "Trait") {
		return fmt.Sprintf("apiVersion: %s/v1alpha1\nkind: Component\nmetadata: {name: app}\nspec:\n  traits:\n  - kind: %s\n    name: %s\n", api, kind, name)
	}
	return fmt.Sprintf("apiVersion: %s/v1alpha1\nkind: %s\nmetadata: {name: app}\nspec:\n  %s:\n    kind: %s\n    name: %s\n", api, resource, field, kind, name)
}

func TestDefaultReferencesPreserveResolution(t *testing.T) {
	for _, api := range []string{"openchoreo.dev", "openriti.dev"} {
		for _, kind := range []string{"ProjectType", "ComponentType", "Trait", "ClusterProjectType", "ClusterComponentType", "ClusterTrait"} {
			for _, remote := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/%s/cluster=%t", api, kind, remote), func(t *testing.T) {
					s := NewServer()
					root := t.TempDir()
					if err := s.indexer.IndexWorkspace(root); err != nil {
						t.Fatal(err)
					}
					uri := definitionURI(filepath.Join(root, "input.yaml"))
					ns, prefix := clusterTestNamespace, "/namespaces/default/"
					if strings.HasPrefix(kind, "Cluster") {
						ns, prefix = "", "/"
					}
					candidate := clusterLocation{Kind: kind, Name: "defaults", Namespace: ns, URI: "openchoreo://ctx" + prefix + strings.ToLower(kind) + "/defaults.yaml"}
					if remote {
						uri = referenceURI
						completeReferences(t, s, "ctx", clusterTestNamespace, 1, []string{kind}, candidate)
					} else {
						source := fmt.Sprintf("apiVersion: %s/v1alpha1\nkind: %s\nmetadata: {name: defaults}\nspec: {workloadType: deployment}\n", api, kind)
						if err := s.IndexFile(definitionURI(filepath.Join(root, "defaults.yaml")), []byte(source)); err != nil {
							t.Fatal(err)
						}
					}
					for _, name := range []string{"default", "production", "Default", "default-service", "deployment/default"} {
						text := defaultReferenceSource(api, kind, name)
						got := referenceErrors(s, uri, text)
						want := 1
						if name == "default" {
							want = 0
						}
						if len(got) != want {
							t.Fatalf("name %q: got %+v, want %d errors", name, got, want)
						}
					}
					text := defaultReferenceSource(api, kind, "default")
					for _, d := range s.DiagnosticsForText(uri, text) {
						if d.Code != nil && (d.Code.Value == "unknown-resource-file" || d.Code.Value == "location-not-found") {
							t.Fatalf("unexpected location diagnostic: %+v", d)
						}
					}
					if actions := s.referenceActions(uri, text, 1, protocol.Range{}); len(actions) != 0 {
						t.Fatalf("unexpected replacement: %+v", actions)
					}
					expected := definitionURI(filepath.Join(root, "default.yaml"))
					if remote {
						candidate.Name = "default"
						candidate.URI = strings.ReplaceAll(candidate.URI, "defaults.yaml", "default.yaml")
						expected = candidate.URI
						completeReferences(t, s, "ctx", clusterTestNamespace, 2, []string{kind}, candidate)
					} else {
						source := fmt.Sprintf("apiVersion: %s/v1alpha1\nkind: %s\nmetadata: {name: default}\nspec: {workloadType: deployment}\n", api, kind)
						if err := s.IndexFile(expected, []byte(source)); err != nil {
							t.Fatal(err)
						}
					}
					locations := callDefinition(t, s, uri, text, "default")
					if len(locations) != 1 || locations[0].URI != expected {
						t.Fatalf("definition: %+v, want %s", locations, expected)
					}
					if got := referenceErrors(s, uri, text); len(got) != 0 {
						t.Fatalf("existing default: %+v", got)
					}
				})
			}
		}
	}
}

func TestDefaultReferencePreservesSchemaErrors(t *testing.T) {
	s := NewServer()
	completeReferences(t, s, "ctx", clusterTestNamespace, 1, []string{"ProjectType"})
	text := defaultReferenceSource("openriti.dev", "ProjectType", "default") + "  specc: true\n"
	found := false
	for _, d := range s.DiagnosticsForText(referenceURI, text) {
		if d.Code != nil && d.Code.Value == missingReferenceCode {
			t.Fatalf("unexpected reference error: %+v", d)
		}
		if d.Code != nil && d.Code.Value == "unknown-field" {
			found = true
		}
	}
	if !found {
		t.Fatal("schema error was suppressed")
	}
}
