// Copyright 2026 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package postrendervalidator

import (
	"context"
	"slices"
	"strings"

	"github.com/openriti-platform/openriti/tools/language-server/lint/indexer"
	"github.com/openriti-platform/openriti/tools/language-server/lint/parser"
)

// SourceDocument is a parsed file snapshot, including unsaved editor content.
type SourceDocument struct {
	Path     string
	Document *parser.DocumentNode
}

// ValidateWorkspace renders every Component/binding independently without reading disk.
func ValidateWorkspace(ctx context.Context, sources []SourceDocument) []Finding {
	all := workspaceDocuments(sources)
	var out []Finding
	for _, source := range sources {
		if ctx.Err() != nil {
			break
		}
		if source.Document == nil || source.Document.Kind != valueComponent || !parser.IsOpenChoreoAPIVersion(source.Document.APIVersion) {
			continue
		}
		// Namespace isolation is essential when an entire workspace is indexed.
		scoped := namespaceDocuments(all, source.Document.Metadata.Namespace)
		index, decodeErrors := buildProjectIndex(scoped)
		if err := decodeErrors[source.Document]; err != nil {
			out = append(out, errorFinding(source.Path, err)...)
			continue
		}
		component := index.componentByDoc(source.Document)
		if component == nil {
			continue
		}
		bindings := index.releaseBindingsForComponent(*component)
		targets := []*parser.DocumentNode{source.Document}
		if len(bindings) > 0 {
			targets = make([]*parser.DocumentNode, 0, len(bindings))
			for _, b := range bindings {
				targets = append(targets, b.doc)
			}
		}
		for _, target := range targets {
			selected, bundle, err := buildWorkspaceBundle(index, *component, target)
			if err != nil {
				out = append(out, errorFinding(source.Path, err)...)
				continue
			}
			diags, err := ValidateBundle(ctx, bundle)
			if err != nil {
				out = append(out, errorFinding(source.Path, err)...)
				continue
			}
			for _, d := range diags {
				file, pos := resolvePostRenderDiagnostic(d, selected.sources(), source.Path)
				out = append(out, newFinding(file, pos, d))
			}
		}
	}
	return dedupeFindings(out)
}

func workspaceDocuments(sources []SourceDocument) []projectDocument {
	var all []projectDocument
	for _, s := range sources {
		if s.Document != nil && parser.IsOpenChoreoAPIVersion(s.Document.APIVersion) {
			all = append(all, projectDocument{file: s.Path, doc: s.Document})
		}
	}
	return all
}

func buildWorkspaceBundle(
	index *projectIndex, component componentEntry, target *parser.DocumentNode,
) (selectedProject, *Bundle, error) {
	selected, err := index.selectRelated(component, target)
	if err != nil {
		return selectedProject{}, nil, err
	}
	for _, embedded := range selected.componentType.obj.Spec.Traits {
		kind := string(embedded.Kind)
		if kind == "" {
			kind = valueTrait
		}
		if slices.ContainsFunc(selected.traits, func(t traitEntry) bool {
			return t.kind == kind && t.name == embedded.Name
		}) {
			continue
		}
		trait, err := index.selectTrait(kind, embedded.Name)
		if err != nil {
			return selectedProject{}, nil, err
		}
		selected.traits = append(selected.traits, trait)
	}
	bundle, err := BundleFromDocuments(selected.documents())
	if err != nil {
		return selectedProject{}, nil, err
	}
	if selected.clusterDataPlane != nil {
		bundle.DataPlane = clusterDataPlaneToDataPlane(*selected.clusterDataPlane.obj.DeepCopy())
	}
	return selected, bundle, nil
}

func namespaceDocuments(all []projectDocument, namespace string) []projectDocument {
	namespace = indexer.NamespaceOrDefault(namespace)
	var scoped []projectDocument
	for _, d := range all {
		if indexer.NamespaceOrDefault(d.doc.Metadata.Namespace) == namespace || strings.HasPrefix(d.doc.Kind, "Cluster") {
			scoped = append(scoped, d)
		}
	}
	return scoped
}
