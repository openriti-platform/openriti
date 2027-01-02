// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package lint

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
	"sigs.k8s.io/yaml"

	"github.com/openriti-platform/openriti/internal/riti/auth"
	clivalidator "github.com/openriti-platform/openriti/tools/language-server/lint/cli-validator"
	"github.com/openriti-platform/openriti/tools/language-server/lint/parser"
	postrendervalidator "github.com/openriti-platform/openriti/tools/language-server/lint/post-render-validator"
	schemavalidator "github.com/openriti-platform/openriti/tools/language-server/lint/pre-render-validator"
	"github.com/openriti-platform/openriti/tools/language-server/lint/ruleengine/template"
	"github.com/openriti-platform/openriti/tools/language-server/lint/targetschema"
)

func newTemplateCmd() *cobra.Command {
	var scope postrendervalidator.TemplateScope
	requireLogin := auth.RequireLogin()
	cmd := &cobra.Command{
		Use:   "template [file|folder]",
		Short: "Render local Components as Kubernetes YAML",
		Long: "Validate local YAML and render Components after authentication. " +
			"Manifests go to stdout and post-render policy findings go to stderr.",
		Example: `  riti lint template ./directory > rendered.yaml
  riti lint template ./component.yaml
  riti lint template ./directory --environment development`,
		Args: func(cmd *cobra.Command, args []string) error {
			if err := cobra.MaximumNArgs(1)(cmd, args); err != nil {
				return templateUsageError(cmd, err)
			}
			if cmd.Flags().Changed("environment") && strings.TrimSpace(scope.Environment) == "" {
				return templateUsageError(cmd, fmt.Errorf("--environment requires a nonempty name"))
			}
			projectSet, namespaceSet := cmd.Flags().Changed("project"), cmd.Flags().Changed("namespace")
			if projectSet != namespaceSet || (projectSet && (strings.TrimSpace(scope.Project) == "" || strings.TrimSpace(scope.Namespace) == "")) {
				return templateUsageError(cmd, fmt.Errorf("--project and --namespace require nonempty names and must be used together"))
			}
			return nil
		},
		RunE: recovered("riti lint template", func(cmd *cobra.Command, args []string) error {
			if err := requireLogin(cmd, args); err != nil {
				return err
			}
			path := "."
			if len(args) != 0 {
				path = args[0]
			}
			return runTemplate(cmd.Context(), path, scope, cmd.OutOrStdout(), cmd.ErrOrStderr())
		}),
	}
	cmd.Flags().StringVar(&scope.Environment, "environment", "", "render Components bound to this environment")
	cmd.Flags().StringVar(&scope.Project, "project", "", "render Components owned by this project")
	cmd.Flags().StringVar(&scope.Namespace, "namespace", "", "namespace of the selected project")
	cmd.SetFlagErrorFunc(templateUsageError)
	// Capture Cobra's default help before the command inherits lint's help.
	cmd.SetHelpFunc(cmd.HelpFunc())
	return cmd
}

func templateUsageError(cmd *cobra.Command, err error) error {
	fmt.Fprintln(cmd.ErrOrStderr(), "Error:", err)
	fmt.Fprint(cmd.ErrOrStderr(), cmd.UsageString())
	return ErrUsage
}

func runTemplate(ctx context.Context, path string, scope postrendervalidator.TemplateScope, stdout, stderr io.Writer) error {
	root, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	inputs, targetFile, err := loadTemplateInputs(root)
	if err != nil {
		return err
	}
	if targetFile != "" {
		root = filepath.Dir(targetFile)
	}
	version, _ := resolveTemplateVersion("", false, stderr)
	if err := template.SetVersion(version); err != nil {
		return fmt.Errorf("applying template version %s: %w", version, err)
	}
	sources, report := validateTemplateInputs(root, targetFile, inputs)
	diagnostics := report.yamlFindings()
	if report.totals().errors > 0 {
		printTextSection(stderr, "YAML VALIDATION", diagnostics, false, false, true)
		return ErrFindings
	}
	resources := make([]schemavalidator.Resource, 0, len(sources))
	for _, source := range sources {
		if parser.IsOpenChoreoAPIVersion(source.Document.APIVersion) {
			resources = append(resources, schemavalidator.Resource{Path: source.Path, Document: source.Document})
		}
	}
	report.preRender = preRenderDiagnostics(schemavalidator.ValidateDocuments(ctx, resources))
	if report.totals().errors > 0 {
		printTextSection(stderr, "YAML VALIDATION", diagnostics, false, false, true)
		printTextSection(stderr, "PRE-RENDER VALIDATION", report.preRender, true, false, true)
		return ErrFindings
	}
	scope.TargetFile = targetFile
	manifests, findings, err := postrendervalidator.RenderWorkspaceTemplates(ctx, sources, scope)
	if err != nil {
		printTextSection(stderr, "YAML VALIDATION", diagnostics, false, false, true)
		printTextSection(stderr, "PRE-RENDER VALIDATION", report.preRender, true, false, true)
		return err
	}
	if err := writeTemplateManifests(stdout, root, manifests); err != nil {
		return err
	}
	if len(diagnostics) > 0 || len(report.preRender) > 0 || len(findings) > 0 {
		fmt.Fprintln(stderr)
	}
	printTextSection(stderr, "YAML VALIDATION", diagnostics, false, false, true)
	printTextSection(stderr, "PRE-RENDER VALIDATION", report.preRender, true, false, true)
	printTextSection(stderr, "POST-RENDER VALIDATION", postRenderDiagnostics(findings), true, false, true)
	return nil
}

func loadTemplateInputs(path string) (map[string][]byte, string, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, "", err
	}
	root, targetFile := path, ""
	if !info.IsDir() {
		if !info.Mode().IsRegular() {
			return nil, "", fmt.Errorf("%s is not a regular file or directory", path)
		}
		root, targetFile = filepath.Dir(path), path
	}
	inputs := make(map[string][]byte)
	load := func(file string) error {
		data, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		inputs[file] = data
		return nil
	}
	if targetFile != "" {
		if err := load(targetFile); err != nil {
			return nil, "", err
		}
	}
	err = fs.WalkDir(os.DirFS(root), ".", func(entryPath string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			if entryPath != "." && targetFile != "" {
				return fs.SkipDir
			}
			return nil
		}
		file := filepath.Join(root, filepath.FromSlash(entryPath))
		ext := strings.ToLower(filepath.Ext(file))
		if file == targetFile || (ext != ".yaml" && ext != ".yml" && ext != ".json") {
			return nil
		}
		info, err := os.Stat(file)
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		if ext == ".json" {
			// JSON CRDs can supply schemas for CEL diagnostics.
			if data, err := os.ReadFile(file); err == nil {
				inputs[file] = data
			}
			return nil
		}
		return load(file)
	})
	return inputs, targetFile, err
}

var templateYAMLLine = regexp.MustCompile(`yaml: line ([0-9]+):`)

func validateTemplateInputs(root, targetFile string, inputs map[string][]byte) ([]postrendervalidator.SourceDocument, ValidationReport) {
	var sources []postrendervalidator.SourceDocument
	var files []string
	names := make(map[string]bool)
	report := newValidationReport(root)
	paths := make([]string, 0, len(inputs))
	for path := range inputs {
		paths = append(paths, path)
	}
	slices.Sort(paths)
	for _, path := range paths {
		data := inputs[path]
		if path != targetFile && (strings.EqualFold(filepath.Ext(path), ".json") || !parser.HasOpenChoreoAPIVersion(data)) {
			continue
		}
		docs, err := parser.ParseYAMLStrict(data)
		if err != nil {
			out := failedFile(path, "yaml-parse-error", err.Error())
			out.problem.Line, out.problem.Column = 1, 1
			if match := templateYAMLLine.FindStringSubmatch(err.Error()); match != nil {
				out.problem.Line, _ = strconv.Atoi(match[1])
			}
			report.files = append(report.files, out)
			continue
		}
		if !parser.HasOpenChoreoAPIVersion(data) {
			continue
		}
		files = append(files, path)
		clivalidator.AddResourceNames(names, docs)
		for _, doc := range docs {
			sources = append(sources, postrendervalidator.SourceDocument{Path: path, Document: doc})
		}
	}
	cfg := fixConfig{schemaScope: targetschema.NewScope(root, inputs)}
	for _, path := range files {
		report.files = append(report.files, safeAnalyze(path, func() fileOutcome { return analyzeFile(path, names, cfg) }))
	}
	return sources, report
}

func writeTemplateManifests(w io.Writer, root string, manifests []postrendervalidator.TemplateManifest) error {
	var stream bytes.Buffer
	for i, manifest := range manifests {
		source, err := filepath.Rel(root, manifest.SourcePath)
		if err != nil {
			return fmt.Errorf("resolve manifest source path: %w", err)
		}
		data, err := yaml.Marshal(manifest.Resource)
		if err != nil {
			return fmt.Errorf("encode rendered manifest: %w", err)
		}
		if i > 0 {
			stream.WriteString("---\n")
		}
		// Escape line breaks and control characters so the path stays inside the comment.
		quoted := strconv.QuoteToGraphic(filepath.ToSlash(source))
		fmt.Fprintln(&stream, "# Source:", quoted[1:len(quoted)-1])
		stream.Write(data)
	}
	_, err := stream.WriteTo(w)
	return err
}
