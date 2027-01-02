// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package codeaction

import (
	"fmt"
	"testing"

	protocol "github.com/tliron/glsp/protocol_3_16"
)

func TestDefaultReferenceFilenameSuggestions(t *testing.T) {
	for _, name := range []string{"default", "Default", "defaul", "deployment/default"} {
		t.Run(name, func(t *testing.T) {
			text := fmt.Sprintf("apiVersion: openriti.dev/v1alpha1\nkind: Component\nmetadata: {name: app}\nspec:\n  componentType:\n    kind: ComponentType\n    name: %s\n", name)
			names := []string{"defaults"}
			diags := FileNameRefDiagnostics(text, names, names)
			actions := fileNameRefFixes("file:///component.yaml", text, nil, protocol.Range{}, names, names)
			if name == "default" {
				if len(diags) != 0 || len(actions) != 0 {
					t.Fatalf("missing default: diagnostics=%+v actions=%+v", diags, actions)
				}
			} else if len(diags) == 0 || len(actions) == 0 {
				t.Fatalf("suggestions lost for %s: diagnostics=%+v actions=%+v", name, diags, actions)
			}
		})
	}
}
