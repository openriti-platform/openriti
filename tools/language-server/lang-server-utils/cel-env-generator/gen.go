// Copyright 2026 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"github.com/google/cel-go/cel"
	apiservercel "k8s.io/apiserver/pkg/cel"

	componentctx "github.com/openriti-platform/openriti/internal/pipeline/component/context"
	resourcepipeline "github.com/openriti-platform/openriti/internal/pipeline/resource"
	"github.com/openriti-platform/openriti/internal/template"
	"github.com/openriti-platform/openriti/internal/validation/component/decltype"
)

const maxMapSize = 1000

type Var struct {
	Name     string          `json:"name"`
	CELType  string          `json:"celType,omitempty"`
	DeclType json.RawMessage `json:"declType,omitempty"`
}

type Ext struct {
	Base            []string `json:"base,omitempty"`
	CustomMacros    []string `json:"customMacros,omitempty"`
	CustomFunctions []string `json:"customFunctions,omitempty"`
	ContextMacros   []string `json:"contextMacros,omitempty"`
}

type EnvDesc struct {
	Kind       string `json:"kind"`
	Variables  []Var  `json:"variables"`
	HasApplied bool   `json:"hasApplied"`
	Extensions Ext    `json:"extensions"`
}

var schemaBased = map[string]bool{
	"parameters":         true,
	"environmentConfigs": true,
}

// environmentFiles is the complete set written by generateForJob.
func environmentFiles() []string {
	return []string{
		"componenttype_celenv.json", "clustercomponenttype_celenv.json",
		"trait_celenv.json", "clustertrait_celenv.json",
		"resourcetype_celenv.json", "clusterresourcetype_celenv.json",
		"workflow_celenv.json", "clusterworkflow_celenv.json",
	}
}

func generateForJob(targetDir string) error {
	baseNames, standardOptions := template.StandardCELExtensions()
	standard, err := cel.NewEnv(standardOptions...)
	if err != nil {
		return fmt.Errorf("construct standard CEL environment: %w", err)
	}
	shared, err := cel.NewEnv(template.BaseCELExtensions()...)
	if err != nil {
		return fmt.Errorf("construct shared template CEL environment: %w", err)
	}
	component, err := shared.Extend(componentctx.CELExtensions()...)
	if err != nil {
		return fmt.Errorf("construct component and trait CEL environment: %w", err)
	}
	sharedExt := describeExtensions(baseNames, standard, shared, shared)
	componentExt := describeExtensions(baseNames, standard, shared, component)

	// Component envs
	compFields := decltype.ExtractFields(reflect.TypeFor[componentctx.ComponentContext](), schemaBased)
	traitFields := decltype.ExtractFields(reflect.TypeFor[componentctx.TraitContext](), schemaBased)
	resFields := decltype.ExtractFields(reflect.TypeFor[resourcepipeline.BaseContext](), schemaBased)

	if err := writeEnv(targetDir, "ComponentType", compFields, false, componentExt); err != nil {
		return err
	}
	if err := writeEnv(targetDir, "ClusterComponentType", compFields, false, componentExt); err != nil {
		return err
	}
	if err := writeEnv(targetDir, "Trait", traitFields, false, componentExt); err != nil {
		return err
	}
	if err := writeEnv(targetDir, "ClusterTrait", traitFields, false, componentExt); err != nil {
		return err
	}
	if err := writeEnv(targetDir, "ResourceType", resFields, true, sharedExt); err != nil {
		return err
	}
	if err := writeEnv(targetDir, "ClusterResourceType", resFields, true, sharedExt); err != nil {
		return err
	}
	if err := writeEnv(targetDir, "Workflow", workflowVars(), false, sharedExt); err != nil {
		return err
	}
	if err := writeEnv(targetDir, "ClusterWorkflow", workflowVars(), false, sharedExt); err != nil {
		return err
	}
	return nil
}

// describeExtensions reports registrations added by the template runtime and
// the selected context. The standard environment includes both CEL's built-ins
// and platform-enabled standard extensions.
func describeExtensions(base []string, standard, shared, target *cel.Env) Ext {
	standardMacros := macroKeys(standard)
	sharedMacros := macroKeys(shared)
	customMacros := make(map[string]struct{})
	contextMacros := make(map[string]struct{})
	for _, macro := range target.Macros() {
		key := macro.MacroKey()
		if _, isStandard := standardMacros[key]; isStandard {
			continue
		}
		_, isShared := sharedMacros[key]
		if macro.IsReceiverStyle() && !isShared {
			contextMacros[macro.Function()] = struct{}{}
		} else {
			customMacros[macro.Function()] = struct{}{}
		}
	}
	for name := range contextMacros {
		delete(customMacros, name)
	}

	customFunctions := make(map[string]struct{})
	for name := range target.Functions() {
		_, isMacro := customMacros[name]
		_, isContextMacro := contextMacros[name]
		if !standard.HasFunction(name) && !isMacro && !isContextMacro {
			customFunctions[name] = struct{}{}
		}
	}
	return Ext{
		Base:            base,
		CustomMacros:    slices.Sorted(maps.Keys(customMacros)),
		CustomFunctions: slices.Sorted(maps.Keys(customFunctions)),
		ContextMacros:   slices.Sorted(maps.Keys(contextMacros)),
	}
}

func macroKeys(env *cel.Env) map[string]struct{} {
	keys := make(map[string]struct{})
	for _, macro := range env.Macros() {
		keys[macro.MacroKey()] = struct{}{}
	}
	return keys
}

func workflowVars() []decltype.FieldInfo {
	// Schema-based fields are handled separately. Include metadata, workflowplane,
	// and externalRefs markers for the loader.
	// Build decl types directly
	metadataType := apiservercel.NewObjectType("WorkflowMetadata", map[string]*apiservercel.DeclField{
		"namespaceName":   apiservercel.NewDeclField("namespaceName", apiservercel.StringType, true, nil, nil),
		"workflowRunName": apiservercel.NewDeclField("workflowRunName", apiservercel.StringType, true, nil, nil),
		"namespace":       apiservercel.NewDeclField("namespace", apiservercel.StringType, true, nil, nil),
		"labels": apiservercel.NewDeclField("labels",
			apiservercel.NewMapType(apiservercel.StringType, apiservercel.StringType, maxMapSize),
			true, nil, nil),
	})
	wfpType := apiservercel.NewObjectType("WorkflowPlaneData", map[string]*apiservercel.DeclField{
		"secretStore": apiservercel.NewDeclField("secretStore", apiservercel.StringType, true, nil, nil),
	})
	return []decltype.FieldInfo{
		{Name: "metadata", DeclType: metadataType},
		{Name: "workflowplane", DeclType: wfpType},
	}
}

func writeEnv(targetDir, kind string, fields []decltype.FieldInfo, hasApplied bool, ext Ext) error {
	declTypes := make([]*apiservercel.DeclType, 0, len(fields)+2)
	for _, f := range fields {
		declTypes = append(declTypes, f.DeclType)
	}
	provider := apiservercel.NewDeclTypeProvider(declTypes...)
	_ = provider

	var vars []Var
	// parameters/envconfigs added separately by schema
	vars = append(vars, Var{Name: "parameters", CELType: "object"})
	vars = append(vars, Var{Name: "environmentConfigs", CELType: "object"})
	for _, f := range fields {
		b, _ := json.Marshal(f.DeclType)
		vars = append(vars, Var{Name: f.Name, CELType: celTypeName(f.DeclType), DeclType: b})
	}

	if hasApplied {
		appliedType := apiservercel.NewMapType(apiservercel.StringType,
			apiservercel.NewObjectType("AppliedEntry", map[string]*apiservercel.DeclField{
				"status": apiservercel.NewDeclField("status", apiservercel.DynType, true, nil, nil),
			}), maxMapSize)
		b, _ := json.Marshal(appliedType)
		vars = append(vars, Var{Name: "applied", CELType: "map(string, AppliedEntry)", DeclType: b})
	}

	desc := EnvDesc{
		Kind:       kind,
		Variables:  vars,
		HasApplied: hasApplied,
		Extensions: ext,
	}
	path := filepath.Join(targetDir, fmt.Sprintf("%s_celenv.json", strings.ToLower(kind)))
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	enc := json.NewEncoder(f)
	enc.SetIndent("", "  ")
	if err := enc.Encode(desc); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

func celTypeName(dt *apiservercel.DeclType) string {
	if dt == nil {
		return "dyn"
	}
	return dt.CelType().String()
}
