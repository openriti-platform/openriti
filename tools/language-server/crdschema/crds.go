// Copyright 2026 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

// Package crdschema loads canonical OpenChoreo resource schemas.
package crdschema

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
	apiext "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions"
	extv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	structuralschema "k8s.io/apiextensions-apiserver/pkg/apiserver/schema"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/apimachinery/pkg/util/validation/field"
	sigyaml "sigs.k8s.io/yaml"
)

type Definition struct {
	OpenAPI *extv1.JSONSchemaProps
	Scope   extv1.ResourceScope
	Storage bool
}

// Parse indexes every served API version in a single OpenChoreo CRD.
func Parse(name string, data []byte) (map[schema.GroupVersionKind]Definition, error) {
	var crd extv1.CustomResourceDefinition
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	var document yaml.Node
	if err := decoder.Decode(&document); err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	if err := decoder.Decode(&document); !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("%s: expected exactly one CRD YAML document", name)
	}
	if err := sigyaml.UnmarshalStrict(data, &crd); err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	spec := crd.Spec
	if crd.APIVersion != extv1.SchemeGroupVersion.String() || crd.Kind != "CustomResourceDefinition" ||
		(spec.Group != "openchoreo.dev" && spec.Group != "openriti.dev") || crd.Name != spec.Names.Plural+"."+spec.Group ||
		len(validation.IsDNS1035Label(spec.Names.Plural)) != 0 || len(validation.IsCIdentifier(spec.Names.Kind)) != 0 ||
		(spec.Scope != extv1.NamespaceScoped && spec.Scope != extv1.ClusterScoped) {
		return nil, fmt.Errorf("%s: invalid OpenChoreo CRD identity", name)
	}
	result := make(map[schema.GroupVersionKind]Definition)
	seen := make(map[string]bool)
	storage := 0
	for _, v := range spec.Versions {
		if len(validation.IsDNS1035Label(v.Name)) != 0 || seen[v.Name] {
			return nil, fmt.Errorf("%s: invalid or duplicate API version %q", name, v.Name)
		}
		seen[v.Name] = true
		if v.Storage {
			storage++
			if !v.Served {
				return nil, fmt.Errorf("%s: storage API version %s must be served", name, v.Name)
			}
		}
		if !v.Served {
			continue
		}
		if v.Schema == nil || v.Schema.OpenAPIV3Schema == nil || v.Schema.OpenAPIV3Schema.Type != "object" {
			return nil, fmt.Errorf("%s: served API version %s must declare an OpenAPI object schema", name, v.Name)
		}
		_, shape, err := Structural(v.Schema.OpenAPIV3Schema)
		if err != nil {
			return nil, fmt.Errorf("%s: served API version %s: %w", name, v.Name, err)
		}
		if errors := structuralschema.ValidateStructural(field.NewPath("schema"), shape); len(errors) != 0 {
			return nil, fmt.Errorf("%s: served API version %s: %w", name, v.Name, errors.ToAggregate())
		}
		gvk := schema.GroupVersionKind{Group: spec.Group, Version: v.Name, Kind: spec.Names.Kind}
		result[gvk] = Definition{OpenAPI: v.Schema.OpenAPIV3Schema, Scope: spec.Scope, Storage: v.Storage}
	}
	if len(result) == 0 {
		return nil, fmt.Errorf("%s: CRD has no served API versions", name)
	}
	if storage != 1 {
		return nil, fmt.Errorf("%s: CRD must declare exactly one storage API version", name)
	}
	return result, nil
}

// Structural converts the Kubernetes v1 schema into the representations used
// by the Kubernetes OpenAPI, CEL, and list validators.
func Structural(props *extv1.JSONSchemaProps) (*apiext.JSONSchemaProps, *structuralschema.Structural, error) {
	internal := new(apiext.JSONSchemaProps)
	if err := extv1.Convert_v1_JSONSchemaProps_To_apiextensions_JSONSchemaProps(props, internal, nil); err != nil {
		return nil, nil, err
	}
	structural, err := structuralschema.NewStructural(internal)
	return internal, structural, err
}

// Set is a collection of CRD files validated together for duplicate identities.
type Set struct {
	Definitions map[schema.GroupVersionKind]Definition
	files       map[schema.GroupKind]string
}

func NewSet() *Set {
	return &Set{Definitions: make(map[schema.GroupVersionKind]Definition), files: make(map[schema.GroupKind]string)}
}

func (s *Set) Add(name string, data []byte) error {
	definitions, err := Parse(name, data)
	if err != nil {
		return err
	}
	for gvk := range definitions {
		if prior, exists := s.files[gvk.GroupKind()]; exists {
			return fmt.Errorf("%s: duplicate resource identity %s (also in %s)", name, gvk.GroupKind(), prior)
		}
	}
	for gvk, def := range definitions {
		s.files[gvk.GroupKind()] = name
		s.Definitions[gvk] = def
	}
	return nil
}

// Sources reads the CRDs listed by the release's kustomization. The returned
// bytes are the original files and can be copied directly to a snapshot.
func Sources(source fs.FS) (map[string][]byte, error) {
	const kustomization = "config/crd/kustomization.yaml"
	data, err := fs.ReadFile(source, kustomization)
	if err != nil {
		return nil, err
	}
	var config struct {
		Resources []string `json:"resources"`
	}
	if err := sigyaml.Unmarshal(data, &config); err != nil {
		return nil, fmt.Errorf("%s: %w", kustomization, err)
	}
	files := make(map[string][]byte)
	set := NewSet()
	for _, resource := range config.Resources {
		name, crd := strings.CutPrefix(resource, "bases/")
		if !crd {
			continue
		}
		if name != path.Base(name) || !strings.HasSuffix(name, ".yaml") {
			return nil, fmt.Errorf("%s: invalid CRD path %q", kustomization, resource)
		}
		if _, exists := files[name]; exists {
			return nil, fmt.Errorf("%s: duplicate CRD path %q", kustomization, resource)
		}
		raw, err := fs.ReadFile(source, "config/crd/"+resource)
		if err != nil {
			return nil, fmt.Errorf("expected CRD %s: %w", resource, err)
		}
		if err := set.Add(name, raw); err != nil {
			return nil, err
		}
		files[name] = raw
	}
	if len(files) == 0 {
		return nil, fmt.Errorf("%s: no CRDs listed under bases/", kustomization)
	}
	return files, nil
}

func Names(files map[string][]byte) []string {
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}
