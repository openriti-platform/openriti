// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package clivalidator

import (
	"fmt"
	"testing"

	"github.com/openriti-platform/openriti/tools/language-server/lint/parser"
)

func TestDefaultReferenceWarnings(t *testing.T) {
	for _, field := range []string{"componentType", "type", "workflow", "allowedTraits", "allowedWorkflows", "deploymentPipelineRef"} {
		for _, name := range []string{"default", "Default", "production", "deployment/default"} {
			t.Run(field+"/"+name, func(t *testing.T) {
				docs, err := parser.ParseYAML([]byte(fmt.Sprintf("apiVersion: openriti.dev/v1alpha1\nkind: Component\nmetadata: {name: app}\nspec:\n  %s: {name: %s}\n", field, name)))
				if err != nil {
					t.Fatal(err)
				}
				for _, exists := range []bool{false, true} {
					names := map[string]bool{}
					if exists {
						names[name] = true
					}
					got := CheckNameReferences(docs[0], names)
					want := 1
					if exists || name == "default" {
						want = 0
					}
					if len(got) != want {
						t.Fatalf("exists %t: %+v, want %d warnings", exists, got, want)
					}
				}
			})
		}
	}
}
