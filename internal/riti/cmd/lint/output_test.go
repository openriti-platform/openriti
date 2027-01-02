// Copyright 2026 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package lint_test

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"sigs.k8s.io/yaml"

	"github.com/openriti-platform/openriti/tools/language-server/lint/templateconfig"
)

func TestLintSuggestsUnknownFieldReplacements(t *testing.T) {
	dir, home := t.TempDir(), authenticatedHome(t)
	t.Setenv(templateconfig.EnvConfigPath, filepath.Join(t.TempDir(), "config.json"))
	if data, err := exec.Command("git", "init", "-q", dir).CombinedOutput(); err != nil {
		t.Fatalf("initialize fixture: %v\n%s", err, data)
	}
	input := `apiVersion: openchoreo.dev/v1alpha1
kind: Project
metadxata:
  name: doclet
specc: {}
`
	writeFixture(t, dir, "project.yaml", input)
	code, stdout, stderr := runCLIAt(t, dir, home, "lint", "./project.yaml")
	if code != 1 || !strings.Contains(stdout, "Unknown field \"metadxata\"\n        Hint: Did you mean \"metadata\"?") ||
		!strings.Contains(stdout, "Unknown field \"specc\"\n        Hint: Did you mean \"spec\"?") {
		t.Fatalf("exit=%d stdout=%s stderr=%s", code, stdout, stderr)
	}
	if raw, err := os.ReadFile(filepath.Join(dir, "project.yaml")); err != nil || string(raw) != input {
		t.Fatalf("lint changed the input: %s, %v", raw, err)
	}
	code, stdout, stderr = runCLIAt(t, dir, home, "lint", "./project.yaml", "-ojson")
	if code != 1 || !json.Valid([]byte(stdout)) || strings.Count(stdout, `"suggestion"`) != 2 {
		t.Fatalf("structured suggestions: exit=%d stdout=%s stderr=%s", code, stdout, stderr)
	}

	input += "metadata: {name: doclet}\nspec: {}\n"
	writeFixture(t, dir, "project.yaml", input)
	code, stdout, stderr = runCLIAt(t, dir, home, "lint", "./project.yaml")
	if code != 1 || !strings.Contains(stdout, "Unknown field \"specc\"") || strings.Contains(stdout, "Did you mean") {
		t.Fatalf("existing keys: exit=%d stdout=%s stderr=%s", code, stdout, stderr)
	}
}

func TestLintOutputFormats(t *testing.T) {
	dir, home := t.TempDir(), authenticatedHome(t)
	t.Setenv(templateconfig.EnvConfigPath, filepath.Join(t.TempDir(), "config.json"))
	if data, err := exec.Command("git", "init", "-q", dir).CombinedOutput(); err != nil {
		t.Fatalf("initialize fixture: %v\n%s", err, data)
	}
	folder := filepath.Join(dir, "manifests")
	nested := filepath.Join(folder, "nested")
	if err := os.MkdirAll(nested, 0o700); err != nil {
		t.Fatal(err)
	}
	writeFixture(t, folder, "invalid.yaml", invalidComponent)
	writeFixture(t, nested, "nested.yaml", strings.ReplaceAll(invalidComponent, "INVALID_NAME_UPPERCASE", "INVALID_NESTED"))

	targets := []struct {
		name     string
		path     string
		findings int
	}{
		{"file", filepath.Join("manifests", "invalid.yaml"), 1},
		{"directory", "manifests", 2},
	}
	for _, target := range targets {
		t.Run(target.name, func(t *testing.T) {
			code, text, stderr := runCLIAt(t, dir, home, "lint", target.path)
			if code != 1 || strings.Count(text, "must consist of lowercase alphanumeric characters") != target.findings {
				t.Fatalf("default text exit=%d stdout=%s stderr=%s", code, text, stderr)
			}
			var expected any
			for _, format := range []string{"json", "yaml", "text"} {
				spellings := [][]string{{"-o" + format}, {"-o", format}, {"--output", format}}
				if format == "text" {
					spellings = append(spellings, []string{"--otext"})
				}
				for _, flags := range spellings {
					for _, before := range []bool{true, false} {
						args := append([]string{"lint", target.path}, flags...)
						if before {
							args = append(append([]string{"lint"}, flags...), target.path)
						}
						code, stdout, stderr := runCLIAt(t, dir, home, args...)
						if code != 1 {
							t.Fatalf("%v exit=%d stdout=%s stderr=%s", args, code, stdout, stderr)
						}
						if format == "text" {
							if stdout != text {
								t.Fatalf("%v differs from default text:\n%s", args, stdout)
							}
							continue
						}
						if stderr != "" {
							t.Fatalf("%v wrote unexpected stderr: %s", args, stderr)
						}
						data := []byte(stdout)
						if format == "yaml" {
							var err error
							data, err = yaml.YAMLToJSON(data)
							if err != nil {
								t.Fatalf("%v invalid YAML: %v", args, err)
							}
						}
						var report any
						if err := json.Unmarshal(data, &report); err != nil {
							t.Fatalf("%v invalid structured report: %v\n%s", args, err, data)
						}
						if expected == nil {
							expected = report
						}
						if strings.Count(string(data), `"name-invalid"`) != target.findings || !reflect.DeepEqual(report, expected) {
							t.Fatalf("%v differs from the canonical JSON report: %s", args, data)
						}
					}
				}
			}
		})
	}
}

func TestInvalidLintOutputDoesNotWrite(t *testing.T) {
	dir, home := t.TempDir(), t.TempDir()
	t.Setenv(templateconfig.EnvConfigPath, filepath.Join(t.TempDir(), "config.json"))
	writeFixture(t, dir, "typo.yaml", typoComponent)
	for _, tc := range []struct {
		flags []string
		want  string
	}{
		{[]string{"-obj"}, "Use -ojson"},
		{[]string{"--obj"}, "Use -ojson"},
		{[]string{"-o"}, "flag needs an argument"},
		{[]string{"--output"}, "flag needs an argument"},
		{[]string{"-oxml"}, "unsupported output format"},
		{[]string{"--output", "xml"}, "unsupported output format"},
		{[]string{"-ojson", "--output", "yaml"}, "specify the output format only once"},
		{[]string{"-ojson", "--otext"}, "specify the output format only once"},
	} {
		args := append([]string{"lint", "--fix", "./typo.yaml"}, tc.flags...)
		code, stdout, stderr := runCLIAt(t, dir, home, args...)
		if code != 2 || !strings.Contains(stderr, tc.want) || strings.Contains(stderr, "Authentication required") {
			t.Fatalf("%v exit=%d stdout=%s stderr=%s", args, code, stdout, stderr)
		}
		data, err := os.ReadFile(filepath.Join(dir, "typo.yaml"))
		if err != nil || string(data) != typoComponent {
			t.Fatalf("%v changed the input: %s, %v", args, data, err)
		}
	}
}

func TestQuietLintOutput(t *testing.T) {
	dir, home := t.TempDir(), authenticatedHome(t)
	t.Setenv(templateconfig.EnvConfigPath, filepath.Join(t.TempDir(), "config.json"))
	if code, stdout, stderr := runCLIAt(t, dir, home, "lint", "-q"); code != 0 || stdout != "" || stderr != "" {
		t.Fatalf("empty directory: exit=%d stdout=%q stderr=%q", code, stdout, stderr)
	}

	writeFixture(t, dir, "valid.yaml", validComponent)
	writeFixture(t, dir, "invalid.yaml", invalidComponent)
	warningDir := t.TempDir()
	writeFixture(t, warningDir, "valid.yaml", validComponent)
	if code, stdout, stderr := runCLIAt(t, warningDir, home, "lint", "--run-render-validation=skip", "."); code != 0 || !strings.Contains(stdout, "No resource with name") {
		t.Fatalf("expected a warning-only fixture: exit=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
	for _, format := range []string{"text", "json", "yaml"} {
		t.Run(format, func(t *testing.T) {
			if code, stdout, stderr := runCLIAt(t, dir, home, "lint", "--quiet", "-o", format, "./valid.yaml"); code != 0 || stdout != "" || stderr != "" {
				t.Fatalf("clean file: exit=%d stdout=%q stderr=%q", code, stdout, stderr)
			}
			if code, stdout, stderr := runCLIAt(t, warningDir, home, "lint", "-q", "-v", "-rv=skip", "-o", format, "."); code != 0 || stdout != "" || stderr != "" {
				t.Fatalf("warning-only directory: exit=%d stdout=%q stderr=%q", code, stdout, stderr)
			}
			code, stdout, stderr := runCLIAt(t, dir, home, "lint", "-q", "-rv=skip", "-o", format, ".")
			errorText, warningText := "name-invalid", "location-not-found"
			if format == "text" {
				errorText = "ERROR invalid.yaml:4  metadata.name"
				warningText = "No resource with name"
			}
			if code != 1 || stderr != "" || !strings.Contains(stdout, errorText) ||
				strings.Contains(stdout, warningText) || strings.Contains(stdout, "Validation failed") {
				t.Fatalf("invalid directory: exit=%d stdout=%q stderr=%q", code, stdout, stderr)
			}
		})
	}

	code, stdout, stderr := runCLIAt(t, dir, home, "lint", "-q", "./invalid.yaml")
	if code != 1 || stderr != "" || !strings.Contains(stdout, "YAML VALIDATION\n  ERROR invalid.yaml:4  metadata.name") {
		t.Fatalf("invalid file: exit=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
}

func TestStructuredOutputPreservesRepairsAndRenderSuggestions(t *testing.T) {
	dir, home := t.TempDir(), authenticatedHome(t)
	t.Setenv(templateconfig.EnvConfigPath, filepath.Join(t.TempDir(), "config.json"))
	if data, err := exec.Command("git", "init", "-q", dir).CombinedOutput(); err != nil {
		t.Fatalf("initialize fixture: %v\n%s", err, data)
	}

	path := filepath.Join(dir, "component.yaml")
	for _, format := range []string{"json", "yaml"} {
		writeFixture(t, dir, "component.yaml", typoComponent)
		code, stdout, stderr := runCLIAt(t, dir, home, "lint", "--fix", "-o", format, path)
		data := []byte(stdout)
		if format == "yaml" {
			var err error
			data, err = yaml.YAMLToJSON(data)
			if err != nil {
				t.Fatal(err)
			}
		}
		var report struct {
			Runs []struct {
				Fixes []struct{ From, To string }
			}
		}
		if err := json.Unmarshal(data, &report); err != nil || code != 0 || len(report.Runs) != 1 ||
			len(report.Runs[0].Fixes) != 1 || report.Runs[0].Fixes[0].From != "componentTyp" ||
			report.Runs[0].Fixes[0].To != "componentType" {
			t.Fatalf("%s: exit=%d json error=%v stdout=%s stderr=%s", format, code, err, stdout, stderr)
		}
		repaired, err := os.ReadFile(path)
		if err != nil || !strings.Contains(string(repaired), "componentType:") {
			t.Fatalf("%s: file was not repaired: %s, %v", format, repaired, err)
		}
	}

	for _, format := range []string{"json", "yaml", "text"} {
		code, stdout, stderr := runCLIAt(t, dir, home, "lint", "--render", "-o", format, path)
		finding, hint := "post-render-error", "add the missing component type or correct spec.componentType"
		if format == "text" {
			finding = "POST-RENDER VALIDATION\n  ERROR component.yaml:7"
			hint = "        Hint: Add the missing component type or correct spec.componentType"
		}
		if code != 1 || !strings.Contains(stdout, finding) || !strings.Contains(stdout, hint) {
			t.Fatalf("%s missed render guidance: exit=%d stdout=%s stderr=%s", format, code, stdout, stderr)
		}
	}
}
