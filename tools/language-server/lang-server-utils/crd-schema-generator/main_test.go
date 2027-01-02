// Copyright 2026 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/openriti-platform/openriti/tools/language-server/lint/templatever"
)

func TestUpdateVersionFile(t *testing.T) {
	// The manifest lists folder-backed versions plus the generated one,
	// sorted ascending with the greatest as latest.
	dir := t.TempDir()
	for _, v := range []string{"template-v1.2.0", "template-v1.3.0"} {
		if err := os.Mkdir(filepath.Join(dir, v), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	latest, err := updateVersionFile(dir, []string{testTemplateV130})
	if err != nil {
		t.Fatalf("updateVersionFile: %v", err)
	}
	if latest != testTemplateV130 {
		t.Errorf("updates latest = %q, want v1.3.0", latest)
	}

	data, err := os.ReadFile(filepath.Join(dir, versionFileName))
	if err != nil {
		t.Fatal(err)
	}
	got, err := templatever.Parse(data)
	if err != nil {
		t.Fatalf("parse manifest: %v (raw: %s)", err, data)
	}

	if got.Latest != testTemplateV130 {
		t.Errorf("latest = %q, want v1.3.0", got.Latest)
	}
	if len(got.Versions) != 2 || got.Versions[0] != "v1.2.0" || got.Versions[1] != testTemplateV130 {
		t.Errorf("versions = %v, want [v1.2.0 v1.3.0]", got.Versions)
	}
}

func TestUpdateVersionFileDropsStaleVersions(t *testing.T) {
	// A version whose folder no longer exists is dropped from the manifest.
	dir := t.TempDir()
	for _, v := range []string{"template-v1.1.0", "template-v1.3.0"} {
		if err := os.Mkdir(filepath.Join(dir, v), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.RemoveAll(filepath.Join(dir, "template-v1.1.0")); err != nil {
		t.Fatal(err)
	}
	if _, err := updateVersionFile(dir, []string{testTemplateV130}); err != nil {
		t.Fatal(err)
	}

	data, err := os.ReadFile(filepath.Join(dir, versionFileName))
	if err != nil {
		t.Fatal(err)
	}
	got, err := templatever.Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Versions) != 1 || got.Versions[0] != testTemplateV130 {
		t.Errorf("versions = %v, want [v1.3.0]", got.Versions)
	}
}

func TestUpdateVersionFileOlderTagKeepsLatest(t *testing.T) {
	// Regenerating an older tag must not demote the latest version.
	dir := t.TempDir()
	for _, v := range []string{"template-v1.2.0", "template-v1.3.0"} {
		if err := os.Mkdir(filepath.Join(dir, v), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	latest, err := updateVersionFile(dir, []string{"v1.2.0"})
	if err != nil {
		t.Fatalf("updateVersionFile: %v", err)
	}
	if latest != testTemplateV130 {
		t.Errorf("latesst = %q, want v1.3.0", latest)
	}

	data, err := os.ReadFile(filepath.Join(dir, versionFileName))
	if err != nil {
		t.Fatal(err)
	}
	got, err := templatever.Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	if got.Latest != testTemplateV130 {
		t.Errorf("latest = %q, want v1.3.0", got.Latest)
	}
}

func TestVersionDir(t *testing.T) {
	if got := versionDir("v1.2.0"); got != "template-v1.2.0" {
		t.Errorf("versionDir(v1.2.0) = %q", got)
	}
}
