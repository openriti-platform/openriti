// Copyright 2026 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package lsp_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	protocol "github.com/tliron/glsp/protocol_3_16"

	"github.com/openriti-platform/openriti/internal/pathutil"
	"github.com/openriti-platform/openriti/tools/language-server/lint/parser"
	"github.com/openriti-platform/openriti/tools/language-server/lsp"
	codecompletion "github.com/openriti-platform/openriti/tools/language-server/lsp/code-completion"
)

func TestComponentEditorSupportForBothAPIGroups(t *testing.T) {
	const component = "kind: Component\nmetadata:\n  name: app\n  namespace: default\nspec:\n  componentType:\n    kind: ComponentType\n    name: deployment/service\n"
	const componentType = "kind: ComponentType\nmetadata:\n  name: service\n  namespace: default\nspec:\n  workloadType: deployment\n"
	for _, version := range []string{parser.OpenChoreoV1Alpha1, parser.OpenRitiV1Alpha1} {
		t.Run(version, func(t *testing.T) {
			api := "apiVersion: " + version + "\n"
			text := api + component

			invalid := strings.Replace(text, "  name: app\n", "  namess: app\n", 1)
			diagnostics := lsp.Validate(invalid)
			require.NotNil(t, findDiagnostic(diagnostics, "unknown-field"))
			require.Nil(t, findDiagnostic(diagnostics, "invalid-apiVersion"))

			edits := codeActions(t, "file:///component.yaml", invalid)
			var actionTitles []string
			for _, action := range edits {
				actionTitles = append(actionTitles, action.Title)
			}
			require.Contains(t, strings.Join(actionTitles, "\n"), "change \"namess\" to \"name\"")

			items, err := codecompletion.Handle(api+"kind: Component\n", 3, 1)
			require.NoError(t, err)
			require.True(t, completionLabels(items)["metadata"], "missing metadata completion")
			require.True(t, completionLabels(items)["spec"], "missing spec completion")

			dir := t.TempDir()
			target := filepath.Join(dir, "service.yaml")
			require.NoError(t, os.WriteFile(target, []byte(api+componentType), 0600))
			server := indexServer(t, dir)
			uri := pathutil.FileURI(filepath.Join(dir, "component.yaml"))
			server.OpenDocument(uri, text, 1)
			position := protocol.TextDocumentPositionParams{
				TextDocument: protocol.TextDocumentIdentifier{URI: uri},
				Position:     protocol.Position{Line: 8, Character: 16},
			}

			help, err := server.Hover(nil, &protocol.HoverParams{TextDocumentPositionParams: position})
			require.NoError(t, err)
			require.NotNil(t, help)
			require.Contains(t, help.Contents.(protocol.MarkupContent).Value, "component type")

			result, err := server.Definition(nil, &protocol.DefinitionParams{TextDocumentPositionParams: position})
			require.NoError(t, err)
			locations, ok := result.([]protocol.Location)
			require.True(t, ok, "expected definition locations, got %T", result)
			require.Len(t, locations, 1)
			require.Equal(t, pathutil.FileURI(target), locations[0].URI)
		})
	}
}
