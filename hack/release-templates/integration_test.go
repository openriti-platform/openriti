// Copyright 2026 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/json"
	"io"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// Opt in because this test runs the real generators and compiler. Everything
// generated is stored in temporary directories; no source files are changed.
func TestReleaseIntegration(t *testing.T) {
	if os.Getenv("OCC_RELEASE_INTEGRATION") != "1" {
		t.Skip("set OCC_RELEASE_INTEGRATION=1 for real generation, compilation and LSP verification")
	}
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	c, err := newCoordinator(root, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	before, err := inventory(filepath.Join(c.root, "tools", "language-server", "templates"))
	if err != nil {
		t.Fatal(err)
	}
	versionBefore, err := os.ReadFile(filepath.Join(c.root, "VERSION"))
	if err != nil {
		t.Fatal(err)
	}
	temporary := t.TempDir()
	currentSnapshot := filepath.Join(temporary, "current-snapshot")
	if err := c.generate(currentSnapshot); err != nil {
		t.Fatal(err)
	}
	buildSource := filepath.Join(temporary, "demonstration-source")
	if err := c.prepare(currentSnapshot, buildSource); err != nil {
		t.Fatal(err)
	}
	version := os.Getenv("OCC_RELEASE_TEST_VERSION")
	if version == "" {
		version = "1.5.0"
	}
	writeTestFile(t, filepath.Join(buildSource, "VERSION"), version+"\n")
	const generatedKind = "GeneratedSchemaProbe"
	const crdFile = "openchoreo.dev_generatedschemaprobes.yaml"
	crd := strings.NewReplacer(
		"projects", "generatedschemaprobes", "kind: Project", "kind: "+generatedKind,
		"properties: {spec: {type: object}}",
		"properties: {spec: {type: object, required: [replicas], properties: {replicas: {type: integer}}}}",
	).Replace(testCRD)
	writeTestFile(t, filepath.Join(buildSource, "config", "crd", "bases", crdFile), crd)
	kustomization := filepath.Join(buildSource, "config", "crd", "kustomization.yaml")
	data, err := os.ReadFile(kustomization)
	if err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, kustomization, strings.Replace(string(data), "resources:\n", "resources:\n  - bases/"+crdFile+"\n", 1))
	demo, err := newCoordinator(buildSource, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	// This disposable working copy has no .git. Read provenance from the
	// original checkout without initializing Git or committing fixture files.
	actualRunner := demo.run
	demo.run = func(dir string, env map[string]string, name string, args ...string) ([]byte, error) {
		if name == "git" {
			dir = c.root
		}
		return actualRunner(dir, env, name, args...)
	}
	snapshotPath := filepath.Join(temporary, "demonstration-snapshot")
	if err := demo.generate(snapshotPath); err != nil {
		t.Fatal(err)
	}
	first, err := inventory(snapshotPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := demo.generate(snapshotPath); err != nil {
		t.Fatal(err)
	}
	second, err := inventory(snapshotPath)
	if err != nil || !maps.Equal(first, second) {
		t.Fatal("real schema/CEL generation is not deterministic", err)
	}
	output := filepath.Join(temporary, "dist")
	platforms := runtime.GOOS + "/" + runtime.GOARCH + " " + os.Getenv("OCC_RELEASE_TEST_PLATFORMS")
	if err := demo.build(snapshotPath, platforms, output); err != nil {
		t.Fatal(err)
	}
	binary := filepath.Join(output, runtime.GOOS, runtime.GOARCH, "riti")
	if runtime.GOOS == windowsOS {
		executable := binary + ".exe"
		if err := copyFile(binary, executable, 0o755); err != nil {
			t.Fatal(err)
		}
		binary = executable
	}
	checkReleaseLinterInventory(t, demo, snapshotPath, binary)
	smokeReleaseBinary(t, binary, generatedKind)
	after, err := inventory(filepath.Join(c.root, "tools", "language-server", "templates"))
	if err != nil || !maps.Equal(before, after) {
		t.Fatal("release build changed historical templates in the checkout")
	}
	versionAfter, err := os.ReadFile(filepath.Join(c.root, "VERSION"))
	if err != nil || string(versionBefore) != string(versionAfter) {
		t.Fatal("release demonstration changed the source VERSION file")
	}
	t.Logf("Verified riti %s with only its release templates; platforms: %s", version, strings.TrimSpace(platforms))
}

// Check the public inventory against the same snapshot checked through the
// hidden compatibility interface by build, including for an upgraded release.
func checkReleaseLinterInventory(t *testing.T, c *coordinator, snapshotPath, binary string) {
	t.Helper()
	home := t.TempDir()
	data, err := c.run(home, map[string]string{"HOME": home, "USERPROFILE": home}, binary, "linter", "--version")
	if err != nil {
		t.Fatal(err)
	}
	var actual binaryInventory
	if err := json.Unmarshal(data, &actual); err != nil {
		t.Fatal(err)
	}
	meta, err := c.validate(snapshotPath)
	if err != nil {
		t.Fatal(err)
	}
	if actual.Version != meta.ReleaseVersion || actual.Latest != meta.TemplateVersion ||
		!slices.Equal(actual.Versions, []string{meta.TemplateVersion}) || !maps.Equal(actual.Files, meta.Files) {
		t.Fatal("linter inventory does not match the compiled release snapshot")
	}
	entries, err := os.ReadDir(home)
	if err != nil || len(entries) != 0 {
		t.Fatalf("linter inventory changed the isolated home: %v, %v", entries, err)
	}
}
