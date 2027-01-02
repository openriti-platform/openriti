// Copyright 2026 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package lint_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestPreRenderSampleCLIModes(t *testing.T) {
	source := filepath.Join("testdata", "pre-render")
	dir := t.TempDir()
	for _, name := range []string{"componenttype.yaml", "component.yaml", "autoscaling-trait.yaml", "storage-trait.yaml", "workload.yaml", "environment.yaml", "dataplane.yaml"} {
		data, err := os.ReadFile(filepath.Join(source, name))
		if err != nil {
			t.Fatal(err)
		}
		if name == "componenttype.yaml" {
			text := strings.ReplaceAll(string(data), "\r\n", "\n")
			text = regexp.MustCompile(`(?m)(        replicas:\n          type: )[^\n]+`).ReplaceAllString(text, `${1}string`)
			text = regexp.MustCompile(`(?m)(          default: )"?2"?$`).ReplaceAllString(text, `${1}"2"`)
			data = []byte(text)
		}
		if err := os.WriteFile(filepath.Join(dir, name), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, mode := range []string{"-recursive", "-b"} {
		for _, jsonOutput := range []bool{false, true} {
			t.Run(mode+map[bool]string{false: "/text", true: "/json"}[jsonOutput], func(t *testing.T) {
				args := []string{"lint", mode}
				if jsonOutput {
					args = append(args, "-ojson")
				}
				args = append(args, dir)
				code, stdout, stderr := runCLI(t, args...)
				finding := "PRE-RENDER VALIDATION"
				if jsonOutput {
					finding = "schema-parameters-mismatch"
				}
				if code != 1 || !strings.Contains(stdout, finding) || !strings.Contains(stdout, "replicas must be of type string") {
					t.Fatalf("exit=%d stdout=%s stderr=%s", code, stdout, stderr)
				}
			})
		}
	}
	code, stdout, stderr := runCLI(t, "lint", "-b", "--run-render-validation=skip", dir)
	if code != 1 || !strings.Contains(stdout, "PRE-RENDER VALIDATION") || strings.Contains(stdout, "POST-RENDER VALIDATION") {
		t.Fatalf("pre-render only: exit=%d stdout=%s stderr=%s", code, stdout, stderr)
	}

	// A matching schema must restore a successful pre-render validation exit code.
	path := filepath.Join(dir, "componenttype.yaml")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	valid := strings.Replace(string(data), "replicas:\n          type: string\n          default: \"2\"", "replicas:\n          type: integer\n          default: 2", 1)
	if string(data) == valid {
		t.Fatal("sample schema changed; update test setup")
	}
	if err := os.WriteFile(path, []byte(valid), 0600); err != nil {
		t.Fatal(err)
	}
	code, stdout, stderr = runCLI(t, "lint", "-recursive", "-rv=skip", dir)
	if code != 0 || strings.Contains(stdout, "PRE-RENDER VALIDATION") {
		t.Fatalf("valid sample: exit=%d stdout=%s stderr=%s", code, stdout, stderr)
	}
}

func TestReleasePreRenderCLIEndToEnd(t *testing.T) {
	source := filepath.Join("..", "..", "..", "..", "tools", "language-server", "lint", "pre-render-validator", "testdata", "releases.yaml")
	dir := t.TempDir()
	data, err := os.ReadFile(source)
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "releases.yaml")
	if err := os.WriteFile(file, data, 0600); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"single", "single-json", "single-yaml", "-recursive", "-b", "json", "yaml"} {
		args := []string{"lint"}
		target := dir
		switch mode {
		case "single":
			target = file
		case "single-json", "single-yaml":
			target = file
			args = append(args, "-o", strings.TrimPrefix(mode, "single-"))
		case "json", "yaml":
			args = append(args, "-recursive", "-o", mode)
		default:
			args = append(args, mode)
		}
		args = append(args, target)
		code, stdout, stderr := runCLI(t, args...)
		if code != 1 {
			t.Fatalf("%s exit=%d stdout=%s stderr=%s", mode, code, stdout, stderr)
		}
		findings := []string{"PRE-RENDER VALIDATION", "        Count too small"}
		if strings.Contains(mode, "json") || strings.Contains(mode, "yaml") {
			findings = []string{"schema-parameters-mismatch", "schema-environment-configs-mismatch", "pre-render-validation-failed"}
		}
		for _, want := range findings {
			if !strings.Contains(stdout, want) {
				t.Fatalf("%s missing %s: %s", mode, want, stdout)
			}
		}
	}
}

func TestLintPostRenderDefaults(t *testing.T) {
	dir, home := t.TempDir(), authenticatedHome(t)
	t.Setenv("OPENCHOREO_TOOLKIT_CONFIG", filepath.Join(t.TempDir(), "config.json"))
	if output, err := exec.Command("git", "init", "-q", dir).CombinedOutput(); err != nil {
		t.Fatalf("initialize fixture: %v\n%s", err, output)
	}
	// The Component is valid on its own, but its ComponentType is missing.
	writeFixture(t, dir, "component.yaml", validComponent)
	for _, tc := range []struct {
		name      string
		args      []string
		wantError bool
	}{
		{"current directory", nil, true},
		{"explicit folder", []string{"."}, true},
		{"batch", []string{"-b", "."}, true},
		{"recursive JSON", []string{"-r", ".", "-ojson"}, true},
		{"batch YAML", []string{"-b", ".", "-oyaml"}, true},
		{"batch override", []string{"-b", ".", "--run-render-validation=skip"}, false},
		{"recursive override", []string{"-r", ".", "-rv=skip"}, false},
		{"single file", []string{"./component.yaml"}, false},
		{"single file with render", []string{"./component.yaml", "--render"}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code, stdout, stderr := runCLIAt(t, dir, home, append([]string{"lint"}, tc.args...)...)
			wantCode := 0
			if tc.wantError {
				wantCode = 1
			}
			finding := "POST-RENDER VALIDATION"
			if strings.Contains(tc.name, "JSON") || strings.Contains(tc.name, "YAML") {
				finding = "post-render-error"
			}
			if code != wantCode || strings.Contains(stdout, finding) != tc.wantError {
				t.Fatalf("exit=%d want=%d stdout=%s stderr=%s", code, wantCode, stdout, stderr)
			}
		})
	}
}

func TestLintRejectsInvalidRenderOptions(t *testing.T) {
	for _, tc := range []struct {
		flags []string
		want  string
	}{
		{[]string{"--render=false"}, "has been replaced by --run-render-validation=skip"},
		{[]string{"--run-render-validation=unknown"}, "unsupported render validation mode"},
		{[]string{"-rv="}, "unsupported render validation mode"},
		{[]string{"-rv"}, "flag needs an argument"},
		{[]string{"--render", "-rv=skip"}, "cannot be used together"},
	} {
		t.Run(strings.Join(tc.flags, " "), func(t *testing.T) {
			args := append([]string{"lint", "."}, tc.flags...)
			code, stdout, stderr := runCLIAt(t, t.TempDir(), t.TempDir(), args...)
			if code != 2 || !strings.Contains(stderr, tc.want) {
				t.Fatalf("exit=%d stdout=%s stderr=%s", code, stdout, stderr)
			}
		})
	}
}

func TestLintRenderShowsRuleAndAffectedSources(t *testing.T) {
	dir, home := t.TempDir(), authenticatedHome(t)
	t.Setenv("OPENCHOREO_TOOLKIT_CONFIG", filepath.Join(t.TempDir(), "config.json"))
	fixtures := filepath.Join("testdata", "pre-render")
	names := []string{"componenttype", "component", "workload"}
	for _, name := range names {
		data, err := os.ReadFile(filepath.Join(fixtures, name+".yaml"))
		if err != nil {
			t.Fatal(err)
		}
		content := strings.ReplaceAll(string(data), "nginx:1.25", "nginx")
		writeFixture(t, dir, name+".yaml", content)
	}
	data, err := os.ReadFile(filepath.Join(dir, "componenttype.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	rules := `  preRenderValidations:
    - rule: '${parameters.port > 8080}'
      message: service port is too low
`
	writeFixture(t, dir, "componenttype.yaml", string(data)+rules)
	code, stdout, stderr := runCLIAt(t, dir, home, "lint", ".", "-rv=skip")
	if code != 1 || !strings.Contains(stdout, "PRE-RENDER VALIDATION\n  ERROR component.yaml:14") ||
		!strings.Contains(stdout, "Rule defined at: componenttype.yaml:") {
		t.Fatalf("pre-render: exit=%d stdout=%s stderr=%s", code, stdout, stderr)
	}
	code, stdout, stderr = runCLIAt(t, dir, home, "lint", ".")
	if code != 1 || !strings.Contains(stdout, "PRE-RENDER VALIDATION") ||
		strings.Contains(stdout, "POST-RENDER VALIDATION") ||
		strings.Count(stdout, "Service port is too low") != 1 ||
		!strings.Contains(stdout, "1 error(s)") {
		t.Fatalf("duplicate pre-render rule: exit=%d stdout=%s stderr=%s", code, stdout, stderr)
	}

	// The full renderer can evaluate metadata, which the local pre-render
	// validator leaves to the renderer. Keep that rule from the joined error.
	writeFixture(t, dir, "componenttype.yaml", string(data)+rules+`    - rule: '${parameters.replicas > 1}'
      message: deployment has too few replicas
    - rule: '${metadata.name == "another-component"}'
      message: component name is unavailable
`)
	code, stdout, stderr = runCLIAt(t, dir, home, "lint", ".", "-ojson")
	if code != 1 || strings.Count(stdout, `"ruleId": "pre-render-validation-failed"`) != 2 ||
		strings.Count(stdout, `"ruleId": "post-render-error"`) != 1 ||
		strings.Count(stdout, "service port is too low") != 1 ||
		strings.Count(stdout, "deployment has too few replicas") != 1 ||
		!strings.Contains(stdout, "component name is unavailable") {
		t.Fatalf("partially duplicated render failure: exit=%d stdout=%s stderr=%s", code, stdout, stderr)
	}

	rules = `  postRenderValidations:
    - target: {group: apps, version: v1, kind: Deployment}
      rule: '${resource.spec.replicas > 1}'
      message: deployment has too few replicas
`
	writeFixture(t, dir, "componenttype.yaml", string(data)+rules)
	code, stdout, stderr = runCLIAt(t, dir, home, "lint", ".")
	if code != 1 || !strings.Contains(stdout, "Rule defined at: componenttype.yaml:") ||
		!strings.Contains(stdout, "Affected Component: component.yaml:1") ||
		!strings.Contains(stdout, "ERROR workload.yaml:11") || !strings.Contains(stdout, "Rule: built-in (image-latest)") {
		t.Fatalf("post-render: exit=%d stdout=%s stderr=%s", code, stdout, stderr)
	}
	code, stdout, stderr = runCLIAt(t, dir, home, "lint", ".", "-ojson")
	if code != 1 || !strings.Contains(stdout, `"relatedLocations"`) ||
		!strings.Contains(stdout, `"text": "Rule definition"`) || !strings.Contains(stdout, `"text": "Affected Component"`) {
		t.Fatalf("structured locations: exit=%d stdout=%s stderr=%s", code, stdout, stderr)
	}
}
