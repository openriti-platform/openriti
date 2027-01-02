// Copyright 2026 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package crdschema

import (
	"strings"
	"testing"
	"testing/fstest"

	"k8s.io/apimachinery/pkg/runtime/schema"
)

const fixture = `# Keep comment and formatting
apiVersion: apiextensions.k8s.io/v1
kind: CustomResourceDefinition
metadata: {name: widgets.openchoreo.dev}
spec:
  group: openchoreo.dev
  names: {plural: widgets, kind: Widget}
  scope: Namespaced
  versions:
    - name: v1alpha1
      served: true
      storage: true
      schema:
        openAPIV3Schema:
          type: object
          properties: {spec: {type: object}}
    - name: v1beta1
      served: true
      storage: false
      schema:
        openAPIV3Schema:
          type: object
          properties: {status: {type: object}}
`

func TestSources(t *testing.T) {
	const filename = "openchoreo.dev_widgets.yaml"
	const crdPath = "config/crd/bases/" + filename
	const configPath = "config/crd/kustomization.yaml"
	source := fstest.MapFS{
		configPath: {Data: []byte("resources: [bases/" + filename + "]\n")},
		crdPath:    {Data: []byte(fixture)},
	}
	files, err := Sources(source)
	if err != nil || string(files[filename]) != fixture {
		t.Fatalf("CRD source bytes unavailable: %v", err)
	}
	set := NewSet()
	if err := set.Add(filename, files[filename]); err != nil {
		t.Fatal(err)
	}
	key := schema.GroupVersionKind{Group: "openchoreo.dev", Version: "v1beta1", Kind: "Widget"}
	if def := set.Definitions[key]; def.OpenAPI == nil || def.OpenAPI.Properties["status"].Type != "object" {
		t.Fatalf("served schema missing: %+v", def)
	}
	err = set.Add("duplicate.yaml", files[filename])
	if err == nil || !strings.Contains(err.Error(), "duplicate resource identity") {
		t.Fatalf("duplicate CRD: %v", err)
	}
	delete(source, crdPath)
	if _, err := Sources(source); err == nil || !strings.Contains(err.Error(), filename) {
		t.Fatalf("missing CRD: %v", err)
	}
}

func TestRejectInvalidCRDs(t *testing.T) {
	for _, tc := range []struct{ name, data, message string }{
		{"malformed", "spec: [", "yaml"},
		{"wrong identity", strings.Replace(fixture, "widgets.openchoreo.dev", "other.openchoreo.dev", 1),
			"invalid OpenChoreo CRD identity"},
		{"missing served schema", strings.Replace(fixture, "openAPIV3Schema:", "openAPIV3Schema: {}\n        ignored:", 1),
			"unknown field"},
		{"empty served schema", strings.ReplaceAll(fixture, "          type: object", "          description: empty"),
			"must declare an OpenAPI object schema"},
		{"multiple documents", fixture + "---\n" + fixture, "exactly one CRD"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := Parse("widgets.yaml", []byte(tc.data)); err == nil || !strings.Contains(err.Error(), tc.message) {
				t.Fatalf("expected %q, got %v", tc.message, err)
			}
		})
	}
}
