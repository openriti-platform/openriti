// Copyright 2026 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"encoding/json"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

const testTemplateV130 = "v1.3.0"

func TestGeneratorCLI(t *testing.T) {
	root := filepath.Join(t.TempDir(), "working directory with spaces")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	binary := filepath.Join(root, "crd-schema-generator")
	if runtime.GOOS == "windows" {
		binary += ".exe"
	}
	build := exec.Command("go", "build", "-o", binary, ".")
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build generator: %v\n%s", err, output)
	}
	write := func(name, content string) {
		t.Helper()
		name = filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	fixture := `apiVersion: apiextensions.k8s.io/v1
kind: CustomResourceDefinition
metadata: {name: projects.openchoreo.dev}
spec:
  group: openchoreo.dev
  scope: Namespaced
  names: {plural: projects, kind: Project}
  versions:
    - name: v1alpha1
      served: true
      storage: true
      schema:
        openAPIV3Schema:
          type: object
          properties: {spec: {type: object}}
`
	for _, source := range []struct{ dir, version string }{{"source one", "1.2.0"}, {"source two", "1.3.0-rc.1"}} {
		write(source.dir+"/VERSION", source.version+"\n")
		write(source.dir+"/config/crd/kustomization.yaml", "resources: [bases/openchoreo.dev_projects.yaml]\n")
		write(source.dir+"/config/crd/bases/openchoreo.dev_projects.yaml", fixture)
	}
	// Sources/output are relative to cwd, even though the config is nested.
	config := `{"templatesDir":"generated schemas","sources":[
		{"root":"source one","version":"v1.2.0"},{"root":"source two"}]}`
	write("configs with spaces/generator.json", config)
	run := func(wantOK bool, args ...string) string {
		t.Helper()
		cmd := exec.Command(binary, args...)
		cmd.Dir = root
		output, err := cmd.CombinedOutput()
		if (err == nil) != wantOK {
			t.Fatalf("run %v: %v\n%s", args, err, output)
		}
		return string(output)
	}
	run(true, "--config", filepath.Join("configs with spaces", "generator.json"))
	snapshot := func() map[string][]byte {
		t.Helper()
		files := make(map[string][]byte)
		generated := os.DirFS(filepath.Join(root, "generated schemas"))
		visit := func(name string, entry os.DirEntry, err error) error {
			if err != nil || entry.IsDir() {
				return err
			}
			data, err := fs.ReadFile(generated, name)
			if err != nil {
				return err
			}
			if !bytes.HasSuffix(data, []byte("\n")) {
				t.Errorf("missing final newline: %s", name)
			}
			files[filepath.Join(root, "generated schemas", filepath.FromSlash(name))] = data
			return nil
		}
		err := fs.WalkDir(generated, ".", visit)
		if err != nil {
			t.Fatal(err)
		}
		return files
	}
	first := snapshot()
	for _, version := range []string{"v1.2.0", testTemplateV130} {
		name := filepath.Join(root, "generated schemas", "template-"+version, "openchoreo.dev_projects.yaml")
		if string(first[name]) != fixture {
			t.Fatalf("CRD bytes changed for %s", version)
		}
	}
	manifest := filepath.Join(root, "generated schemas", versionFileName)
	var got struct {
		Latest   string   `json:"latest"`
		Versions []string `json:"versions"`
	}
	if err := json.Unmarshal(first[manifest], &got); err != nil {
		t.Fatal(err)
	}
	if got.Latest != testTemplateV130 || !reflect.DeepEqual(got.Versions, []string{"v1.2.0", testTemplateV130}) {
		t.Fatalf("invalid manifest: %+v", got)
	}
	run(true, "--config", filepath.Join("configs with spaces", "generator.json"))
	if !reflect.DeepEqual(first, snapshot()) {
		t.Fatal("generation is not deterministic")
	}
	// A compiled binary retains support for a sidecar config without --config.
	write(configFileName, config)
	run(true)
	if !reflect.DeepEqual(first, snapshot()) {
		t.Fatal("sidecar config changed generation output")
	}
	write("bad.json", `{"templatesDir":"invalid output","sources":[{"root":"source one","version":"wrong"}]}`)
	if output := run(false, "--config", "bad.json"); !strings.Contains(output, "invalid version") {
		t.Fatalf("missing invalid-version error: %s", output)
	}
	write("missing-source.json", `{"templatesDir":"invalid output","sources":[{"root":"missing","version":"v1.2.0"}]}`)
	if output := run(false, "--config", "missing-source.json"); !strings.Contains(output, "resolve release version") {
		t.Fatalf("missing source error: %s", output)
	}
	run(false, "--config", "missing-config.json")
	if _, err := os.Stat(filepath.Join(root, "invalid output")); !os.IsNotExist(err) {
		t.Fatal("invalid config/source wrote output")
	}
	write("release.json", `{"templatesDir":"release output","sources":[{"root":"source one","version":"v1.2.0"}]}`)
	run(true, "--config", "release.json", "--template-version", "v1.2.0", "--no-manifest")
	if _, err := os.Stat(filepath.Join(root, "release output", versionFileName)); !os.IsNotExist(err) {
		t.Fatal("--no-manifest wrote the shared manifest")
	}
	output := run(false, "--config", "release.json", "--template-version", "v1.5.0", "--strict")
	if !strings.Contains(output, "does not match VERSION") {
		t.Fatalf("mismatched release version: %s", output)
	}
	write("source one/config/crd/kustomization.yaml", "resources: [bases/missing.yaml]\n")
	if output := run(false, "--config", "release.json", "--strict"); !strings.Contains(output, "expected CRD") {
		t.Fatalf("missing CRD: %s", output)
	}
}
