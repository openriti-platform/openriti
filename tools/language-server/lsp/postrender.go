// Copyright 2026 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package lsp

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/tliron/glsp"
	protocol "github.com/tliron/glsp/protocol_3_16"

	"github.com/openriti-platform/openriti/internal/pathutil"
	"github.com/openriti-platform/openriti/tools/language-server/lint/indexer"
	"github.com/openriti-platform/openriti/tools/language-server/lint/parser"
	postrendervalidator "github.com/openriti-platform/openriti/tools/language-server/lint/post-render-validator"
	prerendervalidator "github.com/openriti-platform/openriti/tools/language-server/lint/pre-render-validator"
	"github.com/openriti-platform/openriti/tools/language-server/lint/targetschema"
	codecompletion "github.com/openriti-platform/openriti/tools/language-server/lsp/code-completion"
	lsputil "github.com/openriti-platform/openriti/tools/language-server/lsp/lsp-util"
)

const (
	postRenderCommand = "openchoreo.runPostRenderValidation"
	postRenderSource  = "openriti-post-render"
	postRenderTimeout = 60 * time.Second
)

// postRenderResult is the JSON payload returned by workspace/executeCommand.
// The extension uses it to build the progress notification and to decide
// whether to offer the Problems panel.
type postRenderResult struct {
	Files         int      `json:"files"`
	Errors        int      `json:"errors"`
	Warnings      int      `json:"warnings"`
	Message       string   `json:"message,omitempty"`
	Details       []string `json:"details,omitempty"`
	Root          string   `json:"root,omitempty"`
	ValidatedURIs []string `json:"validatedUris,omitempty"`
}

// CodeLens offers the post-render action at the top of OpenChoreo YAML files.
func (s *Server) CodeLens(
	context *glsp.Context,
	params *protocol.CodeLensParams,
) ([]protocol.CodeLens, error) {
	if params == nil {
		return nil, fmt.Errorf("missing codeLens parameters")
	}
	uri := params.TextDocument.URI
	text, ok := s.documentText(uri)
	if !ok || !parser.HasOpenChoreoAPIVersion([]byte(text)) {
		return []protocol.CodeLens{}, nil
	}
	if localDocumentPath(uri) == "" {
		return []protocol.CodeLens{}, nil
	}

	return []protocol.CodeLens{{
		Range: protocol.Range{
			Start: protocol.Position{Line: 0, Character: 0},
			End:   protocol.Position{Line: 0, Character: 0},
		},
		Command: &protocol.Command{
			Title:     "Validate Project",
			Command:   postRenderCommand,
			Arguments: []any{uri},
		},
	}}, nil
}

// ExecuteCommand handles openchoreo.runPostRenderValidation. The command takes
// the document URI as its only argument and validates its whole workspace.
func (s *Server) ExecuteCommand(
	context *glsp.Context,
	params *protocol.ExecuteCommandParams,
) (any, error) {
	if params == nil {
		return nil, fmt.Errorf("missing executeCommand parameters")
	}
	if params.Command == clusterValidationCommand {
		return s.runClusterValidation(params.Arguments)
	}
	if params.Command == "openchoreo.requiredFieldsPreview" {
		var request struct {
			URI       string
			Text      string
			Version   int
			Line      int
			Character int
			Indent    string
		}
		if len(params.Arguments) != 1 {
			return nil, fmt.Errorf("missing preview input")
		}
		data, err := json.Marshal(params.Arguments[0])
		if err != nil {
			return nil, err
		}
		if err := json.Unmarshal(data, &request); err != nil {
			return nil, err
		}
		return map[string]any{"version": request.Version, "text": codecompletion.RequiredPreviewWithIndex(request.Text, request.Line, request.Character, request.Indent, request.URI, s.indexer)}, nil
	}
	if params.Command != postRenderCommand {
		return nil, fmt.Errorf("unknown command %q", params.Command)
	}
	uri, err := postRenderURI(params.Arguments)
	if err != nil {
		return nil, err
	}
	// The editor supplies an authoritative snapshot with manual requests. This
	// also repairs stale server buffers before the validation epoch is captured.
	if len(params.Arguments) > 1 {
		data, e := json.Marshal(params.Arguments[1])
		if e != nil {
			return nil, e
		}
		var documents []Document
		if e = json.Unmarshal(data, &documents); e != nil {
			return nil, fmt.Errorf("invalid editor snapshot: %w", e)
		}
		// Validate the complete snapshot before mutating any editor buffers.
		for _, doc := range documents {
			if doc.Version < math.MinInt32 || doc.Version > math.MaxInt32 {
				return nil, fmt.Errorf("document version %d is outside the signed 32-bit range", doc.Version)
			}
		}
		for _, doc := range documents {
			current := s.GetDocument(doc.URI)
			if current == nil || doc.Version < current.Version || doc.Text == current.Text {
				continue
			}
			if fileURIToPath(doc.URI) == "" {
				continue
			}
			if e := s.DidChange(nil, &protocol.DidChangeTextDocumentParams{
				TextDocument:   protocol.VersionedTextDocumentIdentifier{TextDocumentIdentifier: protocol.TextDocumentIdentifier{URI: doc.URI}, Version: lsputil.Integer(doc.Version)},
				ContentChanges: []any{protocol.TextDocumentContentChangeEventWhole{Text: doc.Text}},
			}); e != nil {
				return nil, e
			}
		}
	}
	var project *renderingProjectScope
	if len(params.Arguments) > 2 {
		raw, e := json.Marshal(params.Arguments[2])
		if e != nil {
			return nil, e
		}
		project = &renderingProjectScope{}
		if e := json.Unmarshal(raw, project); e != nil {
			return nil, e
		}
		project.ActiveURI = uri
	}
	return s.runPostRenderValidation(uri, project), nil
}

func postRenderURI(args []any) (string, error) {
	if len(args) == 0 {
		return "", fmt.Errorf("missing document URI for %s", postRenderCommand)
	}
	switch value := args[0].(type) {
	case string:
		if value == "" {
			return "", fmt.Errorf("empty document URI for %s", postRenderCommand)
		}
		return value, nil
	default:
		return "", fmt.Errorf("unsupported document URI argument %T", args[0])
	}
}

func (s *Server) runPostRenderValidation(uri string, scopes ...*renderingProjectScope) postRenderResult {
	s.postRenderMu.Lock()
	if s.postRenderRunning {
		s.postRenderMu.Unlock()
		return postRenderResult{Message: "OpenRiti post-render validation is already running."}
	}
	s.postRenderRunning = true
	epoch := s.postRenderEpoch
	s.postRenderMu.Unlock()
	defer func() {
		s.postRenderMu.Lock()
		s.postRenderRunning = false
		s.postRenderMu.Unlock()
	}()

	activePath := fileURIToPath(uri)
	if activePath == "" {
		return postRenderResult{Errors: 1, Message: "invalid document URI"}
	}

	root := s.postRenderRoot(activePath)
	s.postRenderMu.Lock()
	s.postRenderScope = root
	s.postRenderMu.Unlock()
	files, err := parser.CollectYAMLFiles(root, true)
	if err != nil {
		return s.publishPostRenderFailure(uri, activePath, err)
	}
	files = ensureActiveFile(files, activePath)

	ctx, cancel := context.WithTimeout(context.Background(), postRenderTimeout)
	defer cancel()
	overlays := map[string]string{}
	for _, doc := range s.snapshotOpenDocuments() {
		path := fileURIToPath(doc.URI)
		if pathutil.Within(root, path) {
			overlays[pathutil.PathKey(path)] = doc.Text
			files = ensureActiveFile(files, path)
		}
	}
	schemaOverlays := map[string][]byte{}
	for path, text := range overlays {
		schemaOverlays[path] = []byte(text)
	}
	schemaScope := s.freshTargetSchemaScope(uri, schemaOverlays)
	sources := loadRenderingSources(files, overlays, schemaScope)
	var project *renderingProjectScope
	if len(scopes) > 0 {
		project = scopes[0]
	}
	if project != nil && project.Namespace == "" {
		for _, source := range sources {
			if pathutil.DocumentKey(source.URI) == pathutil.DocumentKey(uri) && source.Doc != nil {
				project.Namespace = indexer.NamespaceOrDefault(source.Doc.Metadata.Namespace)
				break
			}
		}
	}
	sources, err = selectRenderingProject(sources, project)
	if err != nil {
		s.republishStructural(s.clearPostRenderAll(), "")
		return postRenderResult{Errors: 1, Message: err.Error()}
	}
	var parsed []postrendervalidator.SourceDocument
	var pre []prerendervalidator.Resource
	var findings []postrendervalidator.Finding
	snapshotHashes := map[string][32]byte{}
	selectedFiles := map[string]bool{}
	for _, source := range sources {
		path := fileURIToPath(source.URI)
		selectedFiles[path] = true
		snapshotHashes[pathutil.PathKey(path)] = sha256.Sum256([]byte(source.Text))
		var diagnostics []protocol.Diagnostic
		if source.Err != nil {
			diagnostics = []protocol.Diagnostic{parseErrorDiagnostic(source.Err)}
		} else {
			if project != nil && !strings.HasPrefix(source.Doc.Kind, "Cluster") && source.Doc.Metadata.Namespace == "" {
				setSnapshotNamespace(source.Doc, project.Namespace)
			}
			source.Doc.ValidationContext = targetschema.WithResolver(source.Doc.ValidationContext, schemaScope)
			diagnostics = validateDocs([]*parser.DocumentNode{source.Doc})
			parsed = append(parsed, postrendervalidator.SourceDocument{Path: path, Document: source.Doc})
			pre = append(pre, prerendervalidator.Resource{Path: path, Document: source.Doc})
		}
		for _, d := range diagnostics {
			code := ""
			if d.Code != nil {
				code = fmt.Sprint(d.Code.Value)
			}
			severity := valueError
			if d.Severity != nil {
				switch *d.Severity {
				case protocol.DiagnosticSeverityWarning:
					severity = severityWarning
				case protocol.DiagnosticSeverityInformation:
					severity = severityInfo
				case protocol.DiagnosticSeverityHint:
					severity = severityHint
				}
			}
			findings = append(findings, postrendervalidator.Finding{Path: path, Code: code, Severity: severity, Message: d.Message, Line: int(d.Range.Start.Line) + 1, Column: int(d.Range.Start.Character) + 1})
		}
	}
	if project != nil {
		files = nil
		for path := range selectedFiles {
			files = append(files, path)
		}
		sort.Strings(files)
	}
	for _, f := range prerendervalidator.ValidateDocuments(ctx, pre) {
		findings = append(findings, postrendervalidator.Finding{Path: f.Path, Code: f.Code, Severity: string(f.Severity), Message: f.Message, Line: f.Line, Column: f.Column, RuleLocation: f.RuleLocation})
	}
	findings = append(findings, postrendervalidator.ValidateWorkspace(ctx, parsed)...)

	result := s.publishPostRenderFindings(uri, activePath, files, uniqueManualFindings(findings), &epoch, snapshotHashes)
	result.Root = root
	if project != nil {
		result.Root += " (OpenRiti project " + project.ProjectName + ")"
		for _, path := range files {
			result.ValidatedURIs = append(result.ValidatedURIs, pathToDocumentURI(path))
		}
	}
	return result
}

// postRenderRoot uses the containing VS Code workspace folder. Standalone
// documents fall back to their directory; unrelated workspace folders are excluded.
func (s *Server) postRenderRoot(activePath string) string {
	if activePath == "" {
		return ""
	}
	activeDir := filepath.Dir(activePath)
	workspaceRoot := ""
	for _, root := range s.workspaceRootsSnapshot() {
		if !pathutil.Within(root, activePath) {
			continue
		}
		if len(root) > len(workspaceRoot) {
			workspaceRoot = root
		}
	}

	if workspaceRoot != "" {
		return workspaceRoot
	}
	return activeDir
}

func ensureActiveFile(files []string, activePath string) []string {
	active := filepath.Clean(activePath)
	for _, file := range files {
		if pathutil.SamePath(file, active) {
			return files
		}
	}
	return append(files, activePath)
}

func (s *Server) publishPostRenderFailure(activeURI, activePath string, err error) postRenderResult {
	findings := []postrendervalidator.Finding{{
		Path:     activePath,
		Severity: valueError,
		Code:     "post-render-error",
		Message:  err.Error(),
	}}
	return s.publishPostRenderFindings(activeURI, activePath, []string{activePath}, findings, nil)
}

// publishPostRenderFindings stores the new findings, clears findings from the
// previous run that are no longer reported, and republishes every affected
// document with structural diagnostics merged back in.
func (s *Server) publishPostRenderFindings(
	activeURI string,
	activePath string,
	files []string,
	findings []postrendervalidator.Finding,
	expectedEpoch *uint64,
	snapshots ...map[string][32]byte,
) postRenderResult {
	byURI := make(map[string][]protocol.Diagnostic)
	for _, finding := range findings {
		uri := pathToDocumentURI(finding.Path)
		s.rememberFileURI(uri)
		if samePath(finding.Path, activePath) && activeURI != "" {
			uri = activeURI
		}
		text, _ := s.documentText(uri)
		byURI[pathutil.DocumentKey(uri)] = append(byURI[pathutil.DocumentKey(uri)], postRenderDiagnosticForText(finding, text))
	}

	fileSet := make(map[string]struct{}, len(files))
	for _, file := range files {
		fileSet[pathutil.PathKey(file)] = struct{}{}
	}
	if activePath != "" {
		fileSet[pathutil.PathKey(activePath)] = struct{}{}
	}

	s.postRenderMu.Lock()
	if expectedEpoch != nil && *expectedEpoch != s.postRenderEpoch {
		s.postRenderMu.Unlock()
		return postRenderResult{
			Files:   len(files),
			Message: "Files changed during post-render validation; run it again.",
		}
	}
	oldByURI := s.postRenderByURI
	s.postRenderByURI = byURI
	s.postRenderFiles = fileSet
	s.postRenderContentHashes = nil
	if len(snapshots) > 0 {
		s.postRenderContentHashes = snapshots[0]
	}
	s.postRenderMu.Unlock()

	affected := make(map[string]struct{}, len(oldByURI)+len(byURI))
	for uri := range oldByURI {
		affected[pathutil.DocumentKey(uri)] = struct{}{}
	}
	for uri := range byURI {
		affected[pathutil.DocumentKey(uri)] = struct{}{}
	}

	for uri := range affected {
		s.republishCurrentDiagnostics(uri)
	}

	if expectedEpoch != nil {
		s.postRenderMu.Lock()
		stale := *expectedEpoch != s.postRenderEpoch
		s.postRenderMu.Unlock()
		if stale {
			return postRenderResult{Files: len(files), Message: "Files changed during post-render validation; run it again."}
		}
	}
	errors, warnings := 0, 0
	details := make([]string, 0, len(findings))
	for _, finding := range findings {
		switch finding.Severity {
		case valueError:
			errors++
		case severityWarning:
			warnings++
		}
		details = append(details, formatPostRenderFinding(finding))
	}
	message := ""
	if len(findings) == 1 && findings[0].Code == "post-render-error" {
		message = findings[0].Message
	}
	return postRenderResult{
		Files:    len(files),
		Errors:   errors,
		Warnings: warnings,
		Message:  message,
		Details:  details,
	}
}

// formatPostRenderFinding renders one finding as "file:line:column: severity:
// reason" so the extension can show the location and reason together instead
// of only a count. Findings without a resolved location still name the file.
// Fix guidance is appended with the field that should change.
func formatPostRenderFinding(f postrendervalidator.Finding) string {
	location := formatFindingLocation(f.Path, f.Line, f.Column)
	reason := f.Message
	if reason == "" {
		reason = f.Code
	}
	finding := fmt.Sprintf("%s: %s", f.Severity, reason)
	if location != "" {
		finding = fmt.Sprintf("%s: %s: %s", location, f.Severity, reason)
	}
	if f.Fix == "" {
		return finding
	}
	fixLocation := formatFindingLocation(f.FixPath, f.FixLine, f.FixColumn)
	if fixLocation == "" {
		return fmt.Sprintf("%s | Fix: %s", finding, f.Fix)
	}
	return fmt.Sprintf("%s | Fix at %s: %s", finding, fixLocation, f.Fix)
}

// formatFindingLocation renders "file:line:column", omitting the line and
// column when they were not resolved.
func formatFindingLocation(path string, line, column int) string {
	location := path
	if location != "" {
		location = filepath.Base(location)
	}
	if line > 0 {
		location += fmt.Sprintf(":%d", line)
		if column > 0 {
			location += fmt.Sprintf(":%d", column)
		}
	}
	return location
}

func postRenderDiagnostic(finding postrendervalidator.Finding) protocol.Diagnostic {
	line := finding.Line
	column := finding.Column
	if line < 1 {
		line = 1
	}
	if column < 1 {
		column = 1
	}
	start := protocol.Position{
		Line:      lsputil.PositionIndex(line - 1),
		Character: lsputil.PositionIndex(column - 1),
	}
	end := protocol.Position{
		Line:      start.Line,
		Character: min(start.Character+1, math.MaxInt32),
	}
	severity := protocol.DiagnosticSeverityWarning
	switch finding.Severity {
	case valueError:
		severity = protocol.DiagnosticSeverityError
	case severityInfo:
		severity = protocol.DiagnosticSeverityInformation
	case severityHint:
		severity = protocol.DiagnosticSeverityHint
	}
	message := finding.Message
	if finding.Fix != "" {
		message += "\nFix: " + finding.Fix
	}
	return protocol.Diagnostic{
		Range:              protocol.Range{Start: start, End: end},
		Severity:           &severity,
		Code:               &protocol.IntegerOrString{Value: finding.Code},
		Source:             stringPtr(postRenderSource),
		Message:            message,
		RelatedInformation: ruleRelatedInformation(finding.RuleLocation),
	}
}

// mergePostRenderDiagnostics appends the cached post-render findings to a
// structural publish. Keeping them separate is what lets late, debounced
// structural validation complete without erasing post-render results.
func (s *Server) mergePostRenderDiagnostics(uri string, diags []protocol.Diagnostic) []protocol.Diagnostic {
	s.postRenderMu.Lock()
	cached := append([]protocol.Diagnostic(nil), s.postRenderByURI[pathutil.DocumentKey(uri)]...)
	s.postRenderMu.Unlock()
	if len(cached) == 0 {
		return s.mergeClusterValidation(uri, diags)
	}
	merged := make([]protocol.Diagnostic, 0, len(diags)+len(cached))
	merged = append(merged, diags...)
	merged = append(merged, cached...)
	return s.mergeClusterValidation(uri, merged)
}

func (s *Server) documentText(uri string) (string, bool) {
	if doc := s.GetDocument(uri); doc != nil {
		return doc.Text, true
	}
	parsed, err := url.Parse(uri)
	if err != nil || parsed.Scheme != uriSchemeFile {
		return "", false
	}
	data, err := os.ReadFile(fileURIToPath(uri))
	if err != nil {
		return "", false
	}
	return string(data), true
}

func pathToDocumentURI(path string) string { return pathutil.FileURI(path) }

func samePath(a, b string) bool { return pathutil.SamePath(a, b) }

// invalidatePostRenderForEdit clears the previous result when any file used by
// it changes, and republishes structural diagnostics for the affected open
// documents so stale post-render findings disappear immediately.
func (s *Server) invalidatePostRenderForEdit(uri string) {
	if localDocumentPath(uri) == "" {
		if doc := s.GetDocument(uri); doc != nil {
			s.reconcileClusterValidation(uri, doc.Text)
		}
		return
	}
	path := pathutil.PathKey(localDocumentPath(uri))
	current, exists := s.documentText(uri)
	currentHash := sha256.Sum256([]byte(current))
	s.postRenderMu.Lock()
	if _, ok := s.postRenderFiles[path]; !ok && !projectContains(s.postRenderScope, path) {
		s.postRenderMu.Unlock()
		return
	}
	if captured, known := s.postRenderContentHashes[path]; known && exists && captured == currentHash {
		s.postRenderMu.Unlock()
		return
	}
	s.postRenderEpoch++
	uris := keysOfDiagnosticMap(s.postRenderByURI)
	s.postRenderByURI = make(map[string][]protocol.Diagnostic)
	s.postRenderFiles = make(map[string]struct{})
	s.postRenderContentHashes = nil
	s.postRenderMu.Unlock()

	s.republishStructural(uris, "")
}

// invalidatePostRenderForClose invalidates the whole result when a file that
// contributed to it closes. The closing document itself is cleared by the
// normal didClose publish.
func (s *Server) invalidatePostRenderForClose(uri string) {
	if localDocumentPath(uri) == "" {
		s.invalidateClusterValidation(uri)
		return
	}
	path := pathutil.PathKey(localDocumentPath(uri))
	s.postRenderMu.Lock()
	if _, ok := s.postRenderFiles[path]; !ok && !projectContains(s.postRenderScope, path) {
		s.postRenderMu.Unlock()
		return
	}
	s.postRenderEpoch++
	uris := keysOfDiagnosticMap(s.postRenderByURI)
	s.postRenderByURI = make(map[string][]protocol.Diagnostic)
	s.postRenderFiles = make(map[string]struct{})
	s.postRenderContentHashes = nil
	s.postRenderMu.Unlock()

	s.republishStructural(uris, uri)
}

// clearPostRenderAll drops post-render findings, e.g. when the template version
// changes and every previous finding is stale. It returns the URIs that had
// findings so closed files can be cleared too.
func (s *Server) clearPostRenderAll() []string {
	clusterURIs := s.clearClusterValidation()
	s.postRenderMu.Lock()
	s.postRenderEpoch++
	uris := keysOfDiagnosticMap(s.postRenderByURI)
	s.postRenderByURI = make(map[string][]protocol.Diagnostic)
	s.postRenderFiles = make(map[string]struct{})
	s.postRenderContentHashes = nil
	s.postRenderMu.Unlock()
	return append(uris, clusterURIs...)
}

func (s *Server) republishStructural(uris []string, skipURI string) {
	for _, uri := range uris {
		if pathutil.DocumentKey(uri) != pathutil.DocumentKey(skipURI) {
			s.republishCurrentDiagnostics(uri)
		}
	}
}

func keysOfDiagnosticMap(m map[string][]protocol.Diagnostic) []string {
	out := make([]string, 0, len(m))
	for key := range m {
		out = append(out, key)
	}
	return out
}

func projectContains(root, path string) bool { return pathutil.Within(root, path) }
func uniqueManualFindings(findings []postrendervalidator.Finding) []postrendervalidator.Finding {
	var out []postrendervalidator.Finding
	seen := map[string]bool{}
	for _, f := range findings {
		if f.Code == "pre-render-validation-failed" {
			duplicate := false
			for _, other := range findings {
				if other.Path == f.Path && other.Code == "post-render-error" && strings.Contains(other.Message, f.Message) {
					duplicate = true
					break
				}
			}
			if duplicate {
				continue
			}
		}
		key := fmt.Sprintf("%s:%s:%d:%d:%s", f.Path, f.Code, f.Line, f.Column, f.Message)
		if !seen[key] {
			seen[key] = true
			out = append(out, f)
		}
	}
	return out
}

func loadRenderingSources(files []string, overlays map[string]string, schemaScope *targetschema.Scope) []renderingSource {
	var sources []renderingSource
	for _, path := range files {
		text, ok := overlays[pathutil.PathKey(path)]
		if !ok {
			data, exists := schemaScope.Content(path)
			var e error
			if !exists {
				data, e = os.ReadFile(path)
			}
			if e != nil {
				continue
			}
			text = string(data)
		}
		if !parser.HasOpenChoreoAPIVersion([]byte(text)) {
			continue
		}
		docs, e := parser.ParseYAML([]byte(text))
		if e != nil {
			sources = append(sources, renderingSource{URI: pathToDocumentURI(path), Text: text, Err: e})
			continue
		}
		for _, doc := range docs {
			sources = append(sources, renderingSource{URI: pathToDocumentURI(path), Text: text, Doc: doc})
		}
	}
	return sources
}
