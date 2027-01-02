// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package postrendervalidator

import (
	"context"
	"errors"
	"fmt"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/openriti-platform/openriti/tools/language-server/lint/indexer"
	"github.com/openriti-platform/openriti/tools/language-server/lint/parser"
)

// TemplateManifest pairs a rendered resource with the file declaring its Component.
type TemplateManifest struct {
	SourcePath string
	Resource   map[string]any
}

// TemplateScope limits which Components are rendered while keeping shared sources available.
type TemplateScope struct {
	TargetFile  string
	Environment string
	Project     string
	Namespace   string
}

// RenderWorkspaceTemplates renders Components with dependencies from sources.
// targetFile limits rendered Components to that file when nonempty. Policy
// findings do not prevent manifest output, but a render error discards it all.
func RenderWorkspaceTemplates(
	ctx context.Context, sources []SourceDocument, scope TemplateScope,
) ([]TemplateManifest, []Finding, error) {
	docs := workspaceDocuments(sources)
	type namespaceIndex struct {
		index  *projectIndex
		errors map[*parser.DocumentNode]error
	}
	indexes := make(map[string]namespaceIndex)
	var manifests []TemplateManifest
	var findings []Finding
	type resourceIdentity struct {
		apiVersion, kind, namespace, name string
	}
	resourceSources := make(map[resourceIdentity]parser.SourceLocation)
	rendered := 0
	for _, source := range docs {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		if source.doc.Kind != valueComponent || (scope.TargetFile != "" && source.file != scope.TargetFile) {
			continue
		}
		namespace := indexer.NamespaceOrDefault(source.doc.Metadata.Namespace)
		if scope.Namespace != "" && namespace != scope.Namespace {
			continue
		}
		scoped, ok := indexes[namespace]
		if !ok {
			scoped.index, scoped.errors = buildProjectIndex(namespaceDocuments(docs, namespace))
			indexes[namespace] = scoped
		}
		if err := scoped.errors[source.doc]; err != nil {
			return nil, nil, templateSourceError(source.file, err)
		}
		index := scoped.index
		component := index.componentByDoc(source.doc)
		if scope.Project != "" && component.obj.Spec.Owner.ProjectName != scope.Project {
			continue
		}
		target, err := selectTemplateTarget(index, *component, scope.Environment)
		if err != nil {
			return nil, nil, templateSourceError(source.file, err)
		}
		if target == nil {
			continue
		}
		selected, bundle, err := buildWorkspaceBundle(index, *component, target)
		if err != nil {
			return nil, nil, templateSourceError(source.file, err)
		}
		output, failures, err := RenderBundle(ctx, bundle)
		if err != nil {
			return nil, nil, templateSourceError(source.file, fmt.Errorf("render Component %s: %w", component.obj.Name, err))
		}
		rendered++
		for _, resource := range output.Resources {
			object := unstructured.Unstructured{Object: resource.Resource}
			key := resourceIdentity{object.GetAPIVersion(), object.GetKind(), object.GetNamespace(), object.GetName()}
			if key.name != "" {
				location := parser.SourceLocation{Path: source.file, Position: docPosition(source.doc)}
				if previous, exists := resourceSources[key]; exists {
					return nil, nil, fmt.Errorf(
						"duplicate generated resource %s %s %q (namespace %q) at %s:%d:%d and %s:%d:%d",
						key.apiVersion, key.kind, key.name, key.namespace,
						previous.Path, previous.Line, previous.Column, location.Path, location.Line, location.Column)
				}
				resourceSources[key] = location
			}
			manifests = append(manifests, TemplateManifest{SourcePath: source.file, Resource: resource.Resource})
		}
		sources := selected.sources()
		for _, d := range renderedDiagnostics(output, failures, nil, false) {
			findings = append(findings, locateBundleFinding(d, sources, source.file))
		}
	}
	if rendered == 0 {
		if scope.Environment != "" {
			if scope.Project != "" {
				return nil, nil, fmt.Errorf("no Components in project %s/%s have a ReleaseBinding for environment %q",
					scope.Namespace, scope.Project, scope.Environment)
			}
			return nil, nil, fmt.Errorf("no Components have a ReleaseBinding for environment %q", scope.Environment)
		}
		if scope.Project != "" {
			return nil, nil, fmt.Errorf("no Components found for project %s/%s", scope.Namespace, scope.Project)
		}
		return nil, nil, fmt.Errorf("no Components found in the selected input")
	}
	return manifests, dedupeFindings(findings), nil
}

// Template errors retain the resolver's source field when available; the
// Component is only the fallback for errors without a more precise location.
func templateSourceError(path string, err error) error {
	line, column := 0, 0
	var located *locatedError
	if errors.As(err, &located) {
		if located.path != "" {
			path = located.path
		}
		line, column = located.line, located.column
	}
	location := path
	if line > 0 {
		location += fmt.Sprintf(":%d", line)
		if column > 0 {
			location += fmt.Sprintf(":%d", column)
		}
	}
	return fmt.Errorf("%s: %w", location, err)
}

func selectTemplateTarget(
	index *projectIndex, component componentEntry, environment string,
) (*parser.DocumentNode, error) {
	bindings := index.releaseBindingsForComponent(component)
	if environment == "" {
		switch len(bindings) {
		case 0:
			return component.doc, nil
		case 1:
			return bindings[0].doc, nil
		default:
			return nil, fmt.Errorf("multiple ReleaseBindings match Component %q; select one environment with --environment",
				component.obj.Name)
		}
	}
	var target *parser.DocumentNode
	for _, binding := range bindings {
		if binding.obj.Spec.Environment != environment {
			continue
		}
		if target != nil {
			return nil, fmt.Errorf("multiple ReleaseBindings match Component %q in environment %q",
				component.obj.Name, environment)
		}
		target = binding.doc
	}
	return target, nil
}
