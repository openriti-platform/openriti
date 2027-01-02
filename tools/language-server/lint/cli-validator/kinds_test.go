// Copyright 2026 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package clivalidator

import (
	"slices"
	"testing"

	"github.com/openriti-platform/openriti/tools/language-server/lint/ruleengine/template"
)

func TestKindsRespectSelectedTemplate(t *testing.T) {
	original := template.CurrentVersion()
	t.Cleanup(func() { _ = template.SetVersion(original) })
	versions := template.AvailableVersions()
	if len(versions) < 2 {
		t.Skip("requires both an older and a newer embedded release")
	}
	if err := template.SetVersion(versions[0]); err != nil {
		t.Fatal(err)
	}
	oldKinds := template.AllKinds()
	if err := template.SetVersion(versions[len(versions)-1]); err != nil {
		t.Fatal(err)
	}
	var added string
	for _, kind := range template.AllKinds() {
		if !slices.Contains(oldKinds, kind) {
			added = kind
			break
		}
	}
	if added == "" {
		t.Skip("newer release has no additional kinds")
	}

	check := func(kind, want string) {
		t.Helper()
		reports, err := ValidateYAML([]byte("apiVersion: openriti.dev/v1alpha1\nkind: " + kind + "\nmetadata: {name: example}\n"))
		if err != nil || len(reports) != 1 {
			t.Fatalf("validate %s: reports=%+v, error=%v", kind, reports, err)
		}
		found := ""
		for _, diagnostic := range reports[0].Diagnostics {
			switch diagnostic.Code {
			case "crd-schema-unavailable", "unknown-kind":
				found = diagnostic.Code
			}
		}
		if found != want {
			t.Errorf("%s in %s: kind diagnostic = %q, want %q", kind, template.CurrentVersion(), found, want)
		}
	}
	check(added, "")
	if err := template.SetVersion(versions[0]); err != nil {
		t.Fatal(err)
	}
	check(added, "crd-schema-unavailable")
	check("NonexistentKind", "unknown-kind")
}
