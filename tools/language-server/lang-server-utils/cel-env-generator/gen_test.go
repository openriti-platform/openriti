// Copyright 2026 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/google/cel-go/cel"
	"github.com/google/cel-go/common/ast"
	"github.com/google/cel-go/common/types"

	componentctx "github.com/openriti-platform/openriti/internal/pipeline/component/context"
	"github.com/openriti-platform/openriti/internal/template"
)

func TestEnvironmentFilesCompleteAndDeterministic(t *testing.T) {
	directory := t.TempDir()
	if err := generateForJob(directory); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(directory)
	if err != nil || len(entries) != len(environmentFiles()) {
		t.Fatalf("unexpected output count: %d, %v", len(entries), err)
	}
	before := make(map[string]string)
	for _, file := range environmentFiles() {
		data, err := os.ReadFile(filepath.Join(directory, file))
		if err != nil {
			t.Fatal(err)
		}
		var desc EnvDesc
		if err := json.Unmarshal(data, &desc); err != nil || desc.Kind == "" || len(desc.Variables) == 0 {
			t.Fatalf("invalid CEL environment %s: %v", file, err)
		}
		before[file] = string(data)
	}
	if err := generateForJob(directory); err != nil {
		t.Fatal(err)
	}
	for name, expected := range before {
		data, err := os.ReadFile(filepath.Join(directory, name))
		if err != nil || string(data) != expected {
			t.Fatalf("non-deterministic generation of %s: %v", name, err)
		}
	}
}

func TestGeneratedExtensionsMatchRuntimeRegistrations(t *testing.T) {
	directory := t.TempDir()
	if err := generateForJob(directory); err != nil {
		t.Fatal(err)
	}

	// Load the registration groups independently, without the CEL standard
	// library, to check exactly what the generated metadata advertises.
	shared, err := cel.NewCustomEnv(template.CustomFunctions()...)
	if err != nil {
		t.Fatal(err)
	}
	component, err := cel.NewCustomEnv(componentctx.CELExtensions()...)
	if err != nil {
		t.Fatal(err)
	}
	macros := make(map[string]bool)
	for _, macro := range shared.Macros() {
		macros[macro.Function()] = true
	}
	var functions []string
	for name := range shared.Functions() {
		if !macros[name] {
			functions = append(functions, name)
		}
	}
	slices.Sort(functions)
	contextMacros := make(map[string]bool)
	for _, macro := range component.Macros() {
		contextMacros[macro.Function()] = true
	}
	base, _ := template.StandardCELExtensions()
	componentKinds := map[string]bool{
		"ComponentType": true, "ClusterComponentType": true,
		"Trait": true, "ClusterTrait": true,
	}
	for _, file := range environmentFiles() {
		t.Run(file, func(t *testing.T) {
			data, err := os.ReadFile(filepath.Join(directory, file))
			if err != nil {
				t.Fatal(err)
			}
			var desc EnvDesc
			if err := json.Unmarshal(data, &desc); err != nil {
				t.Fatal(err)
			}

			want := Ext{
				Base:            base,
				CustomMacros:    slices.Sorted(maps.Keys(macros)),
				CustomFunctions: functions,
			}
			if componentKinds[desc.Kind] {
				want.ContextMacros = slices.Sorted(maps.Keys(contextMacros))
			}
			got := desc.Extensions
			if !slices.Equal(got.Base, want.Base) || !slices.Equal(got.CustomMacros, want.CustomMacros) ||
				!slices.Equal(got.CustomFunctions, want.CustomFunctions) || !slices.Equal(got.ContextMacros, want.ContextMacros) {
				t.Fatalf("generated extensions = %+v, want %+v", got, want)
			}
		})
	}
}

func TestDiscoverExtensionsTracksRuntimeChanges(t *testing.T) {
	names, options := template.StandardCELExtensions()
	standard, err := cel.NewEnv(options...)
	if err != nil {
		t.Fatal(err)
	}
	shared, err := cel.NewEnv(template.BaseCELExtensions()...)
	if err != nil {
		t.Fatal(err)
	}

	for _, suffix := range []string{"added", "renamed", ""} {
		t.Run("registration_"+suffix, func(t *testing.T) {
			function := "test_function_" + suffix
			macro := "test_macro_" + suffix
			target := shared
			if suffix != "" {
				target, err = shared.Extend(
					cel.Function(function, cel.Overload(function, nil, cel.IntType)),
					cel.Function(macro, cel.Overload(macro, nil, cel.IntType)),
					cel.Macros(cel.GlobalMacro(macro, 0,
						func(factory cel.MacroExprFactory, _ ast.Expr, _ []ast.Expr) (ast.Expr, *cel.Error) {
							return factory.NewLiteral(types.Int(1)), nil
						})),
				)
				if err != nil {
					t.Fatal(err)
				}
			}
			discovered := describeExtensions(names, standard, target, target)
			for _, candidate := range []string{"added", "renamed"} {
				want := suffix == candidate
				if got := slices.Contains(discovered.CustomFunctions, "test_function_"+candidate); got != want {
					t.Errorf("function %s present = %v, want %v", candidate, got, want)
				}
				if got := slices.Contains(discovered.CustomMacros, "test_macro_"+candidate); got != want {
					t.Errorf("macro %s present = %v, want %v", candidate, got, want)
				}
				if slices.Contains(discovered.CustomFunctions, "test_macro_"+candidate) {
					t.Errorf("macro %s also appears as a function", candidate)
				}
			}
		})
	}
}
