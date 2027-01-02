// Copyright 2026 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package celvalidator

import (
	"encoding/json"
	"path"
	"strings"
	"testing"

	"github.com/google/cel-go/cel"

	"github.com/openriti-platform/openriti/tools/language-server/templates"
)

// check compiles and type-checks expr against env, returning the first issue.
func check(t *testing.T, env *cel.Env, expr string) error {
	t.Helper()
	ast, iss := env.Parse(expr)
	if iss != nil && iss.Err() != nil {
		return iss.Err()
	}
	_, iss = env.Check(ast)
	if iss != nil && iss.Err() != nil {
		return iss.Err()
	}
	return nil
}

func TestNewComponentEnvCompilesReceiverMacro(t *testing.T) {
	env, _, err := NewComponentEnv(SchemaOptions{})
	if err != nil {
		t.Fatalf("NewComponentEnv: %v", err)
	}
	if err := check(t, env, `configurations.toConfigFileList()`); err != nil {
		t.Fatalf("toConfigFileList should type-check: %v", err)
	}
	if err := check(t, env, `workload.container.image`); err != nil {
		t.Fatalf("workload.container.image should type-check: %v", err)
	}
}

func TestNewResourceEnvApplied(t *testing.T) {
	env, err := NewResourceEnv(SchemaOptions{})
	if err != nil {
		t.Fatalf("NewResourceEnv: %v", err)
	}
	env, err = WithApplied(env)
	if err != nil {
		t.Fatalf("WithApplied: %v", err)
	}

	valid := `applied.deployment.status.readyReplicas == applied.deployment.status.replicas && applied.deployment.status.replicas > 0`
	if err := check(t, env, valid); err != nil {
		t.Fatalf("applied expression should type-check: %v", err)
	}

	// status is Dyn-typed, so field access beneath it must compile.
	if err := check(t, env, `applied.deployment.status.readyReplicas + 1`); err != nil {
		t.Fatalf("status is dyn and must accept arithmetic: %v", err)
	}
}

func TestNewResourceEnvRejectsUnknownField(t *testing.T) {
	env, err := NewResourceEnv(SchemaOptions{})
	if err != nil {
		t.Fatalf("NewResourceEnv: %v", err)
	}
	env, err = WithApplied(env)
	if err != nil {
		t.Fatalf("WithApplied: %v", err)
	}

	err = check(t, env, `applied.deployment.statu.readyReplicas`)
	if err == nil {
		t.Fatal("unknown field statu should fail type-check")
	}
	if !strings.Contains(err.Error(), "statu") {
		t.Fatalf("error should name the unknown field, got: %v", err)
	}
}

func TestCreateResourceBaseEnvOmitsComponentMacros(t *testing.T) {
	env, err := createResourceBaseEnv()
	if err != nil {
		t.Fatalf("createResourceBaseEnv: %v", err)
	}
	if err := check(t, env, `configurations.toConfigFileList()`); err == nil {
		t.Fatal("component receiver macro must NOT resolve without the context extensions")
	}
}

// The generated descriptor and checker must expose the same runtime helpers,
// without synthesizing legacy aliases that the platform cannot execute.
func TestEnvironmentsMatchGeneratedTemplateHelpers(t *testing.T) {
	data, err := templates.FS.ReadFile("template-version.json")
	if err != nil {
		t.Fatal(err)
	}
	var manifest struct {
		Latest string `json:"latest"`
	}
	if err := json.Unmarshal(data, &manifest); err != nil {
		t.Fatal(err)
	}
	directory := "cel-envs/" + strings.TrimPrefix(manifest.Latest, "v")
	files, err := templates.FS.ReadDir(directory)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 8 {
		t.Fatalf("expected eight CEL environments, got %d", len(files))
	}
	for _, file := range files {
		t.Run(file.Name(), func(t *testing.T) {
			data, err := templates.FS.ReadFile(path.Join(directory, file.Name()))
			if err != nil {
				t.Fatal(err)
			}
			var desc EnvDesc
			if err := json.Unmarshal(data, &desc); err != nil {
				t.Fatal(err)
			}
			built, err := envFor(desc.Kind, SchemaPair{})
			if err != nil {
				t.Fatal(err)
			}
			functions := built.env.Functions()
			macros := map[string]bool{}
			for _, macro := range built.env.Macros() {
				macros[macro.Function()] = true
			}
			for _, name := range append(desc.Extensions.CustomFunctions, desc.Extensions.CustomMacros...) {
				if functions[name] == nil && !macros[name] {
					t.Errorf("generated helper %s is not registered", name)
				}
				if suffix, ok := strings.CutPrefix(name, "riti_"); ok {
					legacy := "oc_" + suffix
					if functions[legacy] != nil || macros[legacy] {
						t.Errorf("unregistered alias %s was added", legacy)
					}
				}
			}
			if err := check(t, built.env, "riti_omit()"); err != nil {
				t.Fatal(err)
			}
			if err := check(t, built.env, "oc_omit()"); err == nil || !strings.Contains(err.Error(), "undeclared reference to 'oc_omit'") {
				t.Fatalf("expected undeclared helper: %v", err)
			}
			if err := check(t, built.env, "[1, 2].all(n, n > 0)"); err != nil {
				t.Fatalf("standard CEL macro failed: %v", err)
			}
		})
	}
}
