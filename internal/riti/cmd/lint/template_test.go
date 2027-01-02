// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package lint_test

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

const templateComponentType = `apiVersion: openriti.dev/v1alpha1
kind: ClusterComponentType
metadata: {name: preview}
spec:
  workloadType: deployment
  environmentConfigs:
    openAPIV3Schema:
      type: object
      properties:
        message: {type: string, default: local}
  resources:
    - id: deployment
      template:
        apiVersion: v1
        kind: ConfigMap
        metadata: {name: '${metadata.name}'}
        data: {message: '${environmentConfigs.message}'}
`

func templateInputs(name, namespace string) string {
	return fmt.Sprintf(`apiVersion: openriti.dev/v1alpha1
kind: Component
metadata: {name: %[1]s, namespace: %[2]s}
spec:
  owner: {projectName: demo}
  componentType: {kind: ClusterComponentType, name: deployment/preview}
---
apiVersion: openriti.dev/v1alpha1
kind: Workload
metadata: {name: %[1]s-workload, namespace: %[2]s}
spec:
  owner: {projectName: demo, componentName: %[1]s}
  container: {image: 'busybox:1.36'}
`, name, namespace)
}

func templateBinding(name, component, environment, value string) string {
	return fmt.Sprintf(`apiVersion: openriti.dev/v1alpha1
kind: ReleaseBinding
metadata: {name: %s, namespace: default}
spec:
  owner: {projectName: demo, componentName: %s}
  environment: %s
  componentTypeEnvironmentConfigs: {message: %s}
`, name, component, environment, value)
}

type templateManifest struct {
	APIVersion string `yaml:"apiVersion"`
	Kind       string
	Metadata   struct{ Name string }
	Data       map[string]string
}

func readTemplateManifests(t *testing.T, text string) []templateManifest {
	t.Helper()
	dec := yaml.NewDecoder(strings.NewReader(text))
	var manifests []templateManifest
	for {
		var manifest templateManifest
		err := dec.Decode(&manifest)
		if errors.Is(err, io.EOF) {
			return manifests
		}
		if err != nil {
			t.Fatalf("invalid YAML stream: %v\n%s", err, text)
		}
		if manifest.APIVersion == "" || manifest.Kind == "" || manifest.Metadata.Name == "" {
			t.Fatalf("expected a named Kubernetes manifest, got %+v", manifest)
		}
		manifests = append(manifests, manifest)
	}
}

func TestLintTemplateOffline(t *testing.T) {
	dir, home := t.TempDir(), authenticatedHome(t)
	nested := filepath.Join(dir, "nested")
	if err := os.Mkdir(nested, 0o700); err != nil {
		t.Fatal(err)
	}
	withPolicy := strings.NewReplacer("apiVersion: v1", "apiVersion: apps/v1", "kind: ConfigMap", "kind: Deployment",
		"data: {message: '${environmentConfigs.message}'}", "spec: {replicas: 3}").Replace(templateComponentType) + `  postRenderValidations:
    - target: {group: apps, version: v1, kind: Deployment}
      rule: '${resource.spec.replicas <= 2}'
      message: preview policy finding
`
	writeFixture(t, dir, "type.yaml", withPolicy)
	writeFixture(t, dir, "a.yaml", templateInputs("alpha", "default"))
	writeFixture(t, dir, "unrelated.yaml", "apiVersion: apps/v1\nkind: [\n")
	writeFixture(t, nested, "b.yaml", strings.ReplaceAll(templateInputs("beta", "default"), "openriti.dev", "openchoreo.dev"))
	code, stdout, stderr := runCLIAt(t, dir, home, "lint", "template")
	if code != 0 || !strings.Contains(stderr, "preview policy finding") || strings.Contains(stdout, "preview policy finding") {
		t.Fatalf("expected YAML and stderr policy findings with exit 0, got %d\nstdout: %s\nstderr: %s", code, stdout, stderr)
	}
	if !strings.HasPrefix(stderr, "\nPOST-RENDER VALIDATION\n") {
		t.Fatalf("expected one blank line before post-render findings:\n%q", stderr)
	}
	docs := strings.Split(stdout, "\n---\n")
	if len(docs) != 2 || !strings.HasPrefix(docs[0], "# Source: a.yaml\n") ||
		!strings.HasPrefix(docs[1], "# Source: nested/b.yaml\n") {
		t.Fatalf("expected each document to start with its Component source path:\n%s", stdout)
	}
	var names []string
	for _, manifest := range readTemplateManifests(t, stdout) {
		names = append(names, manifest.Metadata.Name)
	}
	if !slices.Equal(names, []string{"alpha", "beta"}) {
		t.Fatalf("expected ordered manifests for both Components, got %v", names)
	}
	code, repeated, _ := runCLIAt(t, dir, home, "lint", "template", ".")
	if code != 0 || repeated != stdout {
		t.Fatalf("repeated render changed exit status or YAML: %d\n%s", code, repeated)
	}

	literal := filepath.Join(dir, "template")
	if err := os.Mkdir(literal, 0o700); err != nil {
		t.Fatal(err)
	}
	writeFixture(t, literal, "project.yaml", "apiVersion: openriti.dev/v1alpha1\nkind: Project\nmetadata: {name: demo}\n")
	code, stdout, stderr = runCLIAt(t, dir, authenticatedHome(t), "lint", "./template", "--run-render-validation=skip")
	if code != 0 || !strings.Contains(stdout, "Validation passed") {
		t.Fatalf("literal ./template path did not use lint: %d %q %q", code, stdout, stderr)
	}
}

func TestLintTemplateScopeAndEnvironment(t *testing.T) {
	dir, home := t.TempDir(), authenticatedHome(t)
	writeFixture(t, dir, "type.yaml", templateComponentType)
	writeFixture(t, dir, "app.yaml", templateInputs("app", "default"))
	writeFixture(t, dir, "other.yaml", templateInputs("other", "default"))
	// Competing dependencies and bindings in another namespace must be ignored.
	writeFixture(t, dir, "foreign.yaml", templateInputs("app", "foreign")+"---\n"+
		strings.ReplaceAll(templateBinding("foreign", "app", "staging", "wrong"), "namespace: default", "namespace: foreign"))
	writeFixture(t, dir, "environments.yaml", `apiVersion: openriti.dev/v1alpha1
kind: Environment
metadata: {name: development, namespace: default}
spec: {}
---
apiVersion: openriti.dev/v1alpha1
kind: Environment
metadata: {name: staging, namespace: default}
spec: {}
`)
	writeFixture(t, dir, "development.yaml", templateBinding("dev", "app", "development", "dev-override"))
	code, stdout, stderr := runCLIAt(t, dir, home, "lint", "template", "./app.yaml")
	assertTemplateResult(t, code, stdout, stderr, "app", "dev-override")
	if !strings.HasPrefix(stdout, "# Source: app.yaml\n") {
		t.Fatalf("expected a source comment naming the selected file:\n%s", stdout)
	}

	writeFixture(t, dir, "staging.yaml", templateBinding("stage", "app", "staging", "stage-override"))
	code, stdout, stderr = runCLIAt(t, dir, home, "lint", "template", "./app.yaml")
	if code != 1 || stdout != "" || !strings.Contains(stderr, "--environment") {
		t.Fatalf("expected ambiguous binding error, got %d %q %q", code, stdout, stderr)
	}
	code, stdout, stderr = runCLIAt(t, dir, home, "lint", "template", ".", "--project", "demo", "--namespace", "default", "--environment", "development")
	assertTemplateResult(t, code, stdout, stderr, "app", "dev-override")
	code, stdout, stderr = runCLIAt(t, dir, home, "lint", "template", "--environment", "staging", "./app.yaml")
	assertTemplateResult(t, code, stdout, stderr, "app", "stage-override")

	code, stdout, stderr = runCLIAt(t, dir, home, "lint", "template", ".", "--environment", "absent")
	if code != 1 || stdout != "" || !strings.Contains(stderr, "no Components") {
		t.Fatalf("expected no matching bindings, got %d %q %q", code, stdout, stderr)
	}
	writeFixture(t, dir, "duplicate.yaml", templateBinding("duplicate", "app", "development", "wrong"))
	code, stdout, stderr = runCLIAt(t, dir, home, "lint", "template", "./app.yaml", "--environment", "development")
	if code != 1 || stdout != "" || !strings.Contains(stderr, "multiple ReleaseBindings") {
		t.Fatalf("expected duplicate binding error, got %d %q %q", code, stdout, stderr)
	}
}

func TestLintTemplateRendersRuntimeCELHelpers(t *testing.T) {
	dir, home := t.TempDir(), authenticatedHome(t)
	componentType := strings.NewReplacer(
		"openriti.dev/v1alpha1", "openchoreo.dev/v1alpha1",
		"kind: ConfigMap", "kind: ServiceAccount",
		"message: {type: string, default: local}", "imagePullSecrets: {type: array, items: {type: string}, default: []}",
		"data: {message: '${environmentConfigs.message}'}", `imagePullSecrets: |
          ${size(environmentConfigs.imagePullSecrets) > 0 ? environmentConfigs.imagePullSecrets.map(n, {"name": n}) : riti_omit()}`,
	).Replace(templateComponentType)
	writeFixture(t, dir, "type.yaml", componentType)
	writeFixture(t, dir, "component.yaml", templateInputs("backend", "default"))

	for _, tc := range []struct{ environment, secrets string }{
		{"development", "[]"},
		{"staging", "[registry]"},
		{"production", "[]"},
	} {
		writeFixture(t, dir, tc.environment+".yaml", fmt.Sprintf(`apiVersion: openchoreo.dev/v1alpha1
kind: Environment
metadata: {name: %[1]s, namespace: default}
spec: {}
---
apiVersion: openchoreo.dev/v1alpha1
kind: ReleaseBinding
metadata: {name: backend-%[1]s, namespace: default}
spec:
  owner: {projectName: demo, componentName: backend}
  environment: %[1]s
  componentTypeEnvironmentConfigs: {imagePullSecrets: %[2]s}
`, tc.environment, tc.secrets))
		t.Run(tc.environment, func(t *testing.T) {
			code, stdout, stderr := runCLIAt(t, dir, home, "lint", "template", ".", "--project", "demo", "--namespace", "default", "--environment", tc.environment)
			if code != 0 || stderr != "" {
				t.Fatalf("render failed with exit %d\nstdout: %s\nstderr: %s", code, stdout, stderr)
			}
			var account struct {
				Kind             string
				ImagePullSecrets []struct{ Name string } `yaml:"imagePullSecrets"`
			}
			if err := yaml.Unmarshal([]byte(stdout), &account); err != nil || account.Kind != "ServiceAccount" {
				t.Fatalf("expected a ServiceAccount, got %s (%v)", stdout, err)
			}
			if tc.secrets == "[]" {
				if strings.Contains(stdout, "imagePullSecrets:") {
					t.Fatalf("riti_omit() did not omit imagePullSecrets:\n%s", stdout)
				}
			} else if len(account.ImagePullSecrets) != 1 || account.ImagePullSecrets[0].Name != "registry" {
				t.Fatalf("expected the configured image pull secret:\n%s", stdout)
			}
		})
	}
	// Unsupported legacy helpers must fail preflight with atomic stdout.
	writeFixture(t, dir, "type.yaml", strings.ReplaceAll(componentType, "riti_omit", "oc_omit"))
	code, stdout, stderr := runCLIAt(t, dir, home, "lint", "template", ".", "--environment", "development")
	if code != 1 || stdout != "" || !strings.Contains(stderr, "cel-unknown-name") || !strings.Contains(stderr, "oc_omit") {
		t.Fatalf("expected unsupported helper to block rendering: %d %q %q", code, stdout, stderr)
	}
}

func assertTemplateResult(t *testing.T, code int, stdout, stderr, name, message string) {
	t.Helper()
	if code != 0 || stderr != "" {
		t.Fatalf("unexpected exit or diagnostics: %d %s", code, stderr)
	}
	manifests := readTemplateManifests(t, stdout)
	if len(manifests) != 1 || manifests[0].Metadata.Name != name || manifests[0].Data["message"] != message {
		t.Fatalf("expected %s with message %q, got %+v", name, message, manifests)
	}
}

func TestLintTemplateFailureOutput(t *testing.T) {
	dir, home := t.TempDir(), authenticatedHome(t)
	writeFixture(t, dir, "good-type.yaml", templateComponentType)
	writeFixture(t, dir, "bad-type.yaml", strings.NewReplacer(
		"name: preview", "name: broken", "environmentConfigs.message", "environmentConfigs.message.substring(100)").Replace(templateComponentType))
	writeFixture(t, dir, "a-good.yaml", templateInputs("good", "default"))
	writeFixture(t, dir, "z-bad.yaml", strings.Replace(templateInputs("bad", "default"), "deployment/preview", "deployment/broken", 1))
	missingDependency := t.TempDir()
	writeFixture(t, missingDependency, "component.yaml", templateInputs("orphan", "default"))
	noComponents := t.TempDir()
	writeFixture(t, noComponents, "type.yaml", templateComponentType)
	malformedInput := t.TempDir()
	writeFixture(t, malformedInput, "invalid.yaml", "apiVersion: openriti.dev/v1alpha1\nkind: Component\nspec: [\n")
	for _, tc := range []struct {
		args []string
		code int
		want string
	}{
		{nil, 1, "render Component bad"},
		{[]string{"missing.yaml"}, 1, "missing.yaml"},
		{[]string{missingDependency}, 1, "ClusterComponentType"},
		{[]string{malformedInput}, 1, "yaml-parse-error"},
		{[]string{noComponents}, 1, "no Components"},
		{[]string{"a", "b"}, 2, "at most 1"},
		{[]string{"--environment="}, 2, "nonempty"},
		{[]string{"--output", "json"}, 2, "unknown flag"},
	} {
		code, stdout, stderr := runCLIAt(t, dir, home, append([]string{"lint", "template"}, tc.args...)...)
		if code != tc.code || stdout != "" || !strings.Contains(stderr, tc.want) {
			t.Errorf("args=%v: expected exit %d and %q on stderr, got %d %q %q", tc.args, tc.code, tc.want, code, stdout, stderr)
		}
	}
	code, stdout, stderr := runCLIAt(t, dir, home, "lint", "template", "--help")
	if code != 0 || stderr != "" || !strings.Contains(stdout, "riti lint template [file|folder]") {
		t.Fatalf("expected command help, got %d %q %q", code, stdout, stderr)
	}
}

func TestLintTemplateValidatesInputsBeforeEnvironmentSelection(t *testing.T) {
	home := authenticatedHome(t)
	for _, tc := range []struct {
		name, old, replacement, code string
	}{
		{"unknown kind", "kind: Component", "kind: Componcent", "unknown-kind"},
		{"misspelled kind key", "kind: Component", "knd: Component", "unknown-field"},
		{"nested field", "metadata: {name:", "metadata: {nam:", "unknown-field"},
		{"wrong type", "projectName: demo", "projectName: 42", "invalid-"},
		{"missing field", "owner: {projectName: demo}", "owner: {}", "missing-"},
		{"broken YAML", "kind: Component", "kind: [", "yaml-parse-error"},
		{"broken later document", "container: {image: 'busybox:1.36'}", "container: {image: 'busybox:1.36'}\n---\nkind: [", "yaml-parse-error"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			writeFixture(t, dir, "type.yaml", templateComponentType)
			writeFixture(t, dir, "app.yaml", templateInputs("app", "default"))
			writeFixture(t, dir, "dev.yaml", templateBinding("dev", "app", "development", "dev"))
			writeFixture(t, dir, "environment.yaml", "apiVersion: openriti.dev/v1alpha1\nkind: Environment\nmetadata: {name: development, namespace: default}\nspec: {}\n")
			writeFixture(t, dir, "other.yaml", strings.Replace(templateInputs("other", "default"), tc.old, tc.replacement, 1))
			for _, target := range []string{".", "./app.yaml"} {
				code, stdout, stderr := runCLIAt(t, dir, home, "lint", "template", target, "--environment", "development")
				if code != 1 || stdout != "" || !strings.Contains(stderr, "other.yaml:") ||
					!strings.Contains(stderr, "["+tc.code) || !strings.Contains(stderr, "YAML VALIDATION") {
					t.Fatalf("expected %s before rendering %s, got %d %q %q", tc.code, target, code, stdout, stderr)
				}
			}
		})
	}
}

func TestLintTemplateRequiresLogin(t *testing.T) {
	dir, home := t.TempDir(), t.TempDir()
	writeFixture(t, dir, "invalid.yaml", "apiVersion: openriti.dev/v1alpha1\nkind: [\n")
	code, stdout, stderr := runCLIAt(t, dir, home, "lint", "template")
	if code != 1 || stdout != "" || !strings.Contains(stderr, "Authentication required") ||
		!strings.Contains(stderr, "riti login") || strings.Contains(stderr, "yaml-parse-error") {
		t.Fatalf("expected login requirement before reading inputs, got %d %q %q", code, stdout, stderr)
	}
	code, stdout, stderr = runCLIAt(t, dir, home, "lint", "template", "--help")
	if code != 0 || stderr != "" || !strings.Contains(stdout, "riti lint template") {
		t.Fatalf("expected help without login, got %d %q %q", code, stdout, stderr)
	}
}

func TestLintTemplateRejectsDuplicateGeneratedResources(t *testing.T) {
	dir := t.TempDir()
	writeFixture(t, dir, "type.yaml", strings.Replace(templateComponentType, "${metadata.name}", "fixed-name", 1))
	writeFixture(t, dir, "a.yaml", templateInputs("alpha", "default"))
	writeFixture(t, dir, "b.yaml", templateInputs("beta", "default"))
	code, stdout, stderr := runCLIAt(t, dir, authenticatedHome(t), "lint", "template")
	if code != 1 || stdout != "" || !strings.Contains(stderr, "duplicate generated resource v1 ConfigMap") ||
		!strings.Contains(stderr, "a.yaml:1:1") || !strings.Contains(stderr, "b.yaml:1:1") {
		t.Fatalf("expected conflict with both source locations and no manifests, got %d %q %q", code, stdout, stderr)
	}
}

func TestLintTemplateWarningsAllowRendering(t *testing.T) {
	dir := t.TempDir()
	writeFixture(t, dir, "type.yaml", templateComponentType)
	writeFixture(t, dir, "app.yaml", templateInputs("app", "default")+"\n\n")
	code, stdout, stderr := runCLIAt(t, dir, authenticatedHome(t), "lint", "template")
	if code != 0 || !strings.Contains(stderr, "WARN") || !strings.Contains(stderr, "[consecutive-blank-lines]") {
		t.Fatalf("expected warnings and manifests, got exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	if got := readTemplateManifests(t, stdout); len(got) != 1 {
		t.Fatalf("expected one manifest, got %+v", got)
	}
}

func TestLintTemplateProjectScope(t *testing.T) {
	dir, home := t.TempDir(), authenticatedHome(t)
	writeFixture(t, dir, "type.yaml", templateComponentType)
	writeFixture(t, dir, "selected.yaml", templateInputs("selected", "default"))
	writeFixture(t, dir, "other-project.yaml", strings.ReplaceAll(templateInputs("other", "default"), "projectName: demo", "projectName: other"))
	writeFixture(t, dir, "other-namespace.yaml", templateInputs("foreign", "foreign"))

	code, stdout, stderr := runCLIAt(t, dir, home, "lint", "template", "--project", "demo", "--namespace", "default")
	assertTemplateResult(t, code, stdout, stderr, "selected", "local")
	code, stdout, stderr = runCLIAt(t, dir, home, "lint", "template", "--project", "demo", "--namespace", "foreign")
	assertTemplateResult(t, code, stdout, stderr, "foreign", "local")
	code, stdout, stderr = runCLIAt(t, dir, home, "lint", "template", "--project", "demo")
	if code != 2 || stdout != "" || !strings.Contains(stderr, "must be used together") {
		t.Fatalf("expected usage error, got %d %q %q", code, stdout, stderr)
	}
}

func TestLintTemplateDependencyErrorLocations(t *testing.T) {
	home := authenticatedHome(t)
	for _, kind := range []string{"ClusterDataPlane", "DataPlane", "Environment"} {
		t.Run(kind, func(t *testing.T) {
			dir := t.TempDir()
			writeFixture(t, dir, "type.yaml", templateComponentType)
			// The first Component renders before the later dependency fails.
			writeFixture(t, dir, "a-good.yaml", templateInputs("good", "default"))
			writeFixture(t, dir, "z-bad.yaml", templateInputs("bad", "default"))
			writeFixture(t, dir, "binding.yaml", templateBinding("bad-stage", "bad", "staging", "stage"))
			expectedPath, expectedLine := "staging.yaml", 7
			expectedMessage := fmt.Sprintf(`Environment staging references %s "missing-plane", but it was not found`, kind)
			if kind == "Environment" {
				expectedPath, expectedLine = "binding.yaml", 6
				expectedMessage = `references Environment "staging", but it was not found`
			} else {
				writeFixture(t, dir, "staging.yaml", fmt.Sprintf("apiVersion: openriti.dev/v1alpha1\nkind: Environment\nmetadata:\n  name: staging\n  namespace: default\nspec:\n  dataPlaneRef:\n    kind: %s\n    name: missing-plane\n", kind))
			}
			for _, flags := range [][]string{nil, {"--environment", "staging"}} {
				args := append([]string{"lint", "template", "."}, flags...)
				code, stdout, stderr := runCLIAt(t, dir, home, args...)
				location := fmt.Sprintf("%s:%d:3: ", filepath.Join(dir, expectedPath), expectedLine)
				if code != 1 || stdout != "" || !strings.Contains(stderr, location) || !strings.Contains(stderr, expectedMessage) {
					t.Fatalf("args %v: expected exit 1, empty stdout, %q and %q; got %d %q %q", args, location, expectedMessage, code, stdout, stderr)
				}
				if strings.Contains(stderr, filepath.Join(dir, "z-bad.yaml")+": "+expectedMessage) {
					t.Fatalf("dependency error attributed to the Component: %s", stderr)
				}
			}
		})
	}
}

func TestLintTemplateDefaultReferences(t *testing.T) {
	home := authenticatedHome(t)
	for _, kind := range []string{"Environment", "DataPlane", "ClusterDataPlane"} {
		t.Run(kind, func(t *testing.T) {
			dir := t.TempDir()
			writeFixture(t, dir, "type.yaml", templateComponentType)
			writeFixture(t, dir, "app.yaml", templateInputs("app", "default"))
			environment := "staging"
			if kind == "Environment" {
				environment = "default"
			}
			writeFixture(t, dir, "binding.yaml", templateBinding("binding", "app", environment, "stage"))
			if kind != "Environment" {
				writeFixture(t, dir, "staging.yaml", fmt.Sprintf("apiVersion: openriti.dev/v1alpha1\nkind: Environment\nmetadata: {name: staging, namespace: default}\nspec:\n  dataPlaneRef: {kind: %s, name: default}\n", kind))
			}
			code, stdout, stderr := runCLIAt(t, dir, home, "lint", "template", ".", "--environment", environment)
			assertTemplateResult(t, code, stdout, stderr, "app", "stage")
		})
	}
	for _, kind := range []string{"Trait", "ClusterTrait"} {
		t.Run("required "+kind, func(t *testing.T) {
			dir := t.TempDir()
			definition := strings.Replace(templateComponentType, "  workloadType: deployment", "  workloadType: deployment\n  allowedTraits: [{kind: "+kind+", name: default}]", 1)
			source := strings.Replace(templateInputs("app", "default"), "---", "  traits: [{kind: "+kind+", name: default, instanceName: demo}]\n---", 1)
			if kind == "Trait" {
				definition = strings.ReplaceAll(definition, "ClusterComponentType", "ComponentType")
				source = strings.ReplaceAll(source, "ClusterComponentType", "ComponentType")
			}
			writeFixture(t, dir, "type.yaml", definition)
			writeFixture(t, dir, "app.yaml", source)
			code, stdout, stderr := runCLIAt(t, dir, home, "lint", "template", ".")
			want := "cannot render: required " + kind + " definition \"default\" is unavailable"
			if code != 1 || stdout != "" || !strings.Contains(stderr, want) || strings.Contains(stderr, "[location-not-found]") {
				t.Fatalf("expected rendering failure with no lookup diagnostic, got %d %q %q", code, stdout, stderr)
			}
		})
	}
}
