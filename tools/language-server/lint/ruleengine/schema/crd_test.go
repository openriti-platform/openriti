// Copyright 2026 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package schema

import (
	"context"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
	extv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	sigyaml "sigs.k8s.io/yaml"

	"github.com/openriti-platform/openriti/tools/language-server/crdschema"
	"github.com/openriti-platform/openriti/tools/language-server/lint/ruleengine"
)

func TestCRDValidation(t *testing.T) {
	const rawSchema = `type: object
properties:
  spec:
    type: object
    required: [count]
    properties:
      count: {type: integer, minimum: 1}
      options:
        type: object
        x-kubernetes-map-type: atomic
        additionalProperties: {type: string}
      limit:
        x-kubernetes-int-or-string: true
        anyOf: [{type: integer}, {type: string}]
      note: {type: string, nullable: true}
      payload: {type: object, x-kubernetes-preserve-unknown-fields: true}
      names:
        type: array
        x-kubernetes-list-type: set
        items: {type: string}
      ports:
        type: array
        x-kubernetes-list-type: map
        x-kubernetes-list-map-keys: [name]
        items:
          type: object
          required: [name]
          properties:
            name: {type: string}
      mode: {type: string, enum: [simple, advanced]}
    x-kubernetes-validations:
      - rule: "self.count <= 5"
        message: "count must be at most five"
`
	var props extv1.JSONSchemaProps
	if err := sigyaml.Unmarshal([]byte(rawSchema), &props); err != nil {
		t.Fatal(err)
	}
	crd, err := NewCRD(crdschema.Definition{OpenAPI: &props, Scope: extv1.NamespaceScoped}, "openchoreo.dev/v1alpha1", "Widget")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, input, code string
	}{
		{"valid extensions", "count: 2\n  limit: '50%'\n  options: {one: good}\n  note: null\n  payload: {extra: true}\n  names: [one, two]\n  ports: [{name: one}, {name: two}]", ""},
		{"missing required", "mode: simple", "missing-widget.spec.count"},
		{"enum", "count: 2\n  mode: other", "invalid-widget.spec.mode"},
		{"map value", "count: 2\n  options: {one: 3}", "invalid-widget.spec.options.one"},
		{"unknown field", "counnt: 3", "unknown-field"},
		{"int or string", "count: 2\n  limit: true", "invalid-widget.spec.limit"},
		{"minimum", "count: 0", "invalid-widget.spec.count"},
		{"set list", "count: 2\n  names: [one, one]", "crd-list-invalid"},
		{"map list", "count: 2\n  ports: [{name: one}, {name: one}]", "crd-list-invalid"},
		{"CEL", "count: 6", "crd-cel-validation"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := "apiVersion: openchoreo.dev/v1alpha1\nkind: Widget\nmetadata: {name: demo}\nspec:\n  " + tc.input
			var doc yaml.Node
			if err := yaml.Unmarshal([]byte(raw), &doc); err != nil {
				t.Fatal(err)
			}
			findings := crd.Validate(context.Background(), doc.Content[0], "widget")
			if tc.code == "" {
				if len(findings) > 0 {
					t.Fatalf("unexpected findings: %+v", findings)
				}
				return
			}
			if !slices.ContainsFunc(findings, func(finding ruleengine.Diagnostic) bool {
				return finding.Code == tc.code && finding.Range.Start.Line >= 4 &&
					(tc.code != "unknown-field" || finding.SuggestedReplacement == "count") &&
					(tc.code != "crd-cel-validation" || strings.Contains(finding.Message, "at most five"))
			}) {
				t.Fatalf("expected %s with a source line, got %+v", tc.code, findings)
			}
		})
	}
}
