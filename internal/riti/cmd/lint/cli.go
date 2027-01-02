// Copyright 2025 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

// Package lint implements the riti lint command line. It owns the command
// tree, argument dispatch, validation, and report rendering; the rules
// themselves live in the ruleengine and fixer packages.
package lint

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/openriti-platform/openriti/internal/pathutil"
	"github.com/openriti-platform/openriti/internal/version"
	clivalidator "github.com/openriti-platform/openriti/tools/language-server/lint/cli-validator"
	"github.com/openriti-platform/openriti/tools/language-server/lint/fixer"
	"github.com/openriti-platform/openriti/tools/language-server/lint/parallel"
	"github.com/openriti-platform/openriti/tools/language-server/lint/parser"
	postrendervalidator "github.com/openriti-platform/openriti/tools/language-server/lint/post-render-validator"
	schemavalidator "github.com/openriti-platform/openriti/tools/language-server/lint/pre-render-validator"
	"github.com/openriti-platform/openriti/tools/language-server/lint/ruleengine"
	"github.com/openriti-platform/openriti/tools/language-server/lint/ruleengine/template"
	"github.com/openriti-platform/openriti/tools/language-server/lint/suppress"
	"github.com/openriti-platform/openriti/tools/language-server/lint/targetschema"
	"github.com/openriti-platform/openriti/tools/language-server/lint/templateconfig"
)

// linterVersion supplies the linter_version field in the structured report.
//
// The linter ships inside riti, so it reports riti's own version rather than a
// separate linter version: the binary contract is one binary and one version.
// riti's version is set at build time with
// -ldflags "-X github.com/openriti-platform/openriti/internal/version.version=<ver>",
// and reads "not-set" in an unlinked build.
func linterVersion() string { return version.Get().Version }

const usageText = `riti - OpenRiti linter

Usage:
  riti lint                             recursively validate the current directory
  riti lint <folder>                    recursively validate the folder
  riti lint <file.yaml>          validate a configuration YAML file
  riti lint template [file|folder]  render local Components and print Kubernetes YAML
  riti lint -b <folder>          validate YAML files directly in the folder only
  riti lint -r <folder>     validate YAML files in the folder and all subfolders
  riti lint <target> -ojson            print the result as JSON
  riti lint <target> -oyaml            print the result as YAML
  riti lint <target> --otext           print the result as text
  riti lint help                      show this help (same as -h/--h/--help)

Validation checks YAML files that declare an OpenRiti apiVersion
(e.g. openriti.dev/v1alpha1) or a legacy OpenChoreo apiVersion
(e.g. openchoreo.dev/v1alpha1). Other YAML files are ignored.

Template versions:
  Validation runs against a template version, which defines the JSON schema
  used for a given OpenRiti version. The version is resolved with this
  precedence:
    1. --template-version on the validation command (also saved as current)
    2. the saved selection from a previous validation run
    3. the latest template version

Commands:
  lint <file>                   validate the given YAML file and report issues
  lint -b <folder>              validate all .yaml/.yml files in the given folder
                                       (subfolders are NOT scanned)
  lint --recursive <folder>         scan every subfolder recursively using path/filepath
                                       and validate all .yaml/.yml files found
  lint <file|folder> -o FORMAT   choose json, yaml, or text (default text)
  lint -fix <file|folder>       repair what can be repaired safely:
                                         - a misspelled field, kind, or enum value
                                         - trailing whitespace, repeated blank
                                           lines, CRLF line endings, the final
                                           newline, comments and indentation
                                       Renames only apply when a single schema
                                       field is within 3 edits, the field is
                                       missing, and no sibling already uses the
                                       name. Ambiguous candidates are reported as
                                       skipped and left alone. Only supported
                                       resource YAML is touched, and '# occ:ignore'
                                       suppressions are honored. The file is
                                       written atomically, then validated again
                                       so the report shows what is left to do.
  lint --template-version <v>   validate using template version <v> and save it as
                                       the current template version (e.g. v1.2.0, v1.3.0,
                                       or latest)
  help / -h / --h / --help                   show this help

Resource location validation:
  All commands also report a "location-not-found" WARNING when a resource name
  referenced in the file (e.g. spec.componentType.name, spec.workflow.name,
  spec.allowedWorkflows[].name, spec.allowedTraits[].name,
  spec.deploymentPipelineRef.name) does not resolve to a resource defined in
  the workspace. The workspace scope used to resolve references depends on the
  mode:
    <file>                    the whole repo containing the file (git root,
                            or the file's containing directory if Git lookup fails)
    -b <folder>             only YAML files directly inside the folder
    <folder> / -recursive      the folder and all of its subfolders

Options:
  -b        batch mode: validate YAML files directly inside the given folder only
  -r, --recursive, -recursive
            scan the folder and all subfolders recursively for YAML files
  --render  enable post-render validation for a file
  --run-render-validation=skip, -rv=skip
            skip post-render validation, which runs by default for folders
  -o, --output FORMAT
            select json, yaml, or text. For example, -ojson or -o json
  -fix      repair misspelled field, kind and enum values and normalize YAML
            formatting in place, then report the issues that remain
  -p N      validate up to N files in parallel (default: number of CPUs)
  -q, --quiet
            print only errors; no output if there are none
  -v        include full diagnostic locations and codes, plus debug detail
  -no-color accepted for compatibility; text output uses plain severity labels

Suppression:
  Diagnostics can be suppressed with comments in the YAML file:
    # occ:ignore <code>[, <code2> ...]  suppress the listed codes on this line
    # occ:ignore                         suppress every code on this line
    # occ:ignore-file <code>[...]       suppress the listed codes for this whole file
    # occ:ignore-file                    suppress every code for this whole file
  Use a code list of "all" to mean every code. The not-openchoreo structural
  error cannot be suppressed. See docs/cli-usage.md for the full list of
  diagnostic codes.
`

// recovered decorates a command's RunE so that a panic becomes a clean
// internal-error report on stderr and a runtime failure, instead of the raw Go
// crash trace a panic would otherwise print. It mirrors the LSP's
// handler-recovery wrappers, and replaces the process-scope recovery the
// toolkit wrapped around its standalone main: as a subtree there is no single
// entry point left to wrap, so each leaf recovers for itself.
func recovered(scope string, fn func(*cobra.Command, []string) error) func(*cobra.Command, []string) error {
	return func(c *cobra.Command, args []string) (err error) {
		defer func() {
			if r := recover(); r != nil {
				fmt.Fprintf(os.Stderr, "%s\n%s", panicMessage(scope, r), debug.Stack())
				err = &ExitError{Code: 1}
			}
		}()
		return fn(c, args)
	}
}

// panicMessage formats the headline for a recovered panic, mirroring the
// language server's reportPanic.
func panicMessage(scope string, recovered any) string {
	return fmt.Sprintf("internal error in %s: %v", scope, recovered)
}

// reportPanicLog logs a recovered panic with its stack trace to stderr and
// returns an error carrying the same message so the caller can surface it.
func reportPanicLog(scope string, recovered any) error {
	msg := panicMessage(scope, recovered)
	fmt.Fprintf(os.Stderr, "%s\n%s", msg, debug.Stack())
	return fmt.Errorf("%s", msg)
}

// safeAnalyze wraps a per-file analyzer so a panic becomes a per-file error
// instead of aborting the run, mirroring the LSP's handler-recovery wrappers.
func safeAnalyze(path string, fn func() fileOutcome) (out fileOutcome) {
	defer func() {
		if recovered := recover(); recovered != nil {
			out = failedFile(path, "internal-error", reportPanicLog("analyzing "+path, recovered).Error())
		}
	}()
	return fn()
}

// normalizeTemplateVersion maps a user-supplied version string to a known
// template version, treating "" and "latest" as the latest template version.
// It returns "" when the version is unknown.
func normalizeTemplateVersion(v string) string {
	if v == "" || v == "latest" {
		return template.LatestVersion
	}
	for _, av := range template.AvailableVersions() {
		if v == av {
			return av
		}
	}
	return ""
}

// resolveTemplateVersion computes the template version to use for a
// validation run. Precedence: an explicit version from the command line,
// then the persisted selection, then the latest template version. When an
// explicit version is given it is also persisted as the current selection.
// It returns the resolved version and a short source description.
func resolveTemplateVersion(explicit string, quiet bool, stderr io.Writer) (version, source string) {
	if explicit != "" {
		ver := normalizeTemplateVersion(explicit)
		if ver == "" {
			fmt.Fprintf(stderr, "Error: unknown template version %q (available: %s)\n",
				explicit, strings.Join(template.AvailableVersions(), ", "))
			return "", ""
		}
		if err := templateconfig.Save(ver); err != nil && !quiet {
			fmt.Fprintf(stderr, "Warning: could not save template version: %v\n", err)
		}
		return ver, "command line"
	}
	persisted, err := templateconfig.Load()
	if err != nil && !quiet {
		fmt.Fprintf(stderr, "Warning: could not read template config: %v\n", err)
	}
	if persisted != "" {
		if ver := normalizeTemplateVersion(persisted); ver != "" {
			return ver, "saved selection"
		}
	}
	return template.LatestVersion, "default (latest)"
}

// validateFlags is the raw set of flags accepted by `riti lint`.
type validateFlags struct {
	batch           bool
	recursive       bool
	output          outputFormat
	parallel        int
	quiet           bool
	verbose         bool
	templateVersion string
	fix             bool
	render          bool
	skipRender      bool
}

// runValidate validates the target using the parsed CLI options.
func runValidate(f validateFlags, path string, stdout, stderr io.Writer) error {
	cfg := fixConfig{enabled: f.fix, maxDistance: fixer.DefaultMaxDistance}

	resolvedVersion, versionSource := resolveTemplateVersion(f.templateVersion, f.quiet, stderr)
	if resolvedVersion == "" {
		return ErrUsage
	}
	if err := template.SetVersion(resolvedVersion); err != nil {
		fmt.Fprintf(stderr, "Error: applying template version %s: %v\n", resolvedVersion, err)
		return ErrFindings
	}

	if f.verbose && !f.quiet {
		fmt.Fprintf(stderr, "DEBUG parallel: %d\n", f.parallel)
		fmt.Fprintf(stderr, "DEBUG path: %s\n", path)
		fmt.Fprintf(stderr, "DEBUG template-version: %s (%s)\n", resolvedVersion, versionSource)
	}

	info, err := os.Stat(path)
	if err != nil {
		report := newValidationReport(path)
		report.problem = failedFile(path, "file-read-error", err.Error()).problem
		return report.write(f.output, f.quiet, f.verbose, stdout, stderr)
	}
	if info.IsDir() && !f.batch && !f.recursive {
		fmt.Fprintf(stderr, "Error: %s is a folder; use -b to validate all YAML files or -r to scan subfolders\n\n", path)
		fmt.Fprint(stdout, usageText)
		return ErrUsage
	}

	scopeRoot := path
	if !info.IsDir() {
		scopeRoot = filepath.Dir(path)
	}
	if sources, e := targetschema.ReadSources(scopeRoot, info.IsDir() && f.recursive); e == nil {
		cfg.schemaScope = targetschema.NewScope(scopeRoot, sources)
	}
	if info.IsDir() {
		return collectFolderReport(path, f, cfg).write(f.output, f.quiet, f.verbose, stdout, stderr)
	}

	report := collectFileReport(path, cfg)
	if report.files[0].isOpenChoreo {
		// Component rendering and pre-render checks need related sibling resources.
		if siblings, err := parser.CollectYAMLFiles(filepath.Dir(path), false); err == nil {
			report.collectRuntimeFindings(siblings, f.render)
		}
	}
	return report.write(f.output, f.quiet, f.verbose, stdout, stderr)
}

// ValidateForApply runs the single-file document preflight used by riti apply.
func ValidateForApply(path string) ValidationReport {
	report := collectFileReport(path, fixConfig{})
	report.fixHint = path
	return report
}

func collectFileReport(path string, cfg fixConfig) ValidationReport {
	report := newValidationReport(path)
	report.files = []fileOutcome{safeAnalyze(path, func() fileOutcome { return analyzeFile(path, nil, cfg) })}
	return report
}

// runPostRenderValidation renders the OpenChoreo documents found in the given
// files as one bundle and reports the post-render diagnostics. The bundle needs
// the ComponentType, the Component and the Workload together, so a single-file
// run has to be given its siblings rather than just the file it was asked
// about. It returns the diagnostics with the file they belong to; a diagnostic
// that cannot be attributed to one document is attached to the first file.
func runPostRenderValidation(files []string) []diagnosticJSON {
	return postRenderDiagnostics(postrendervalidator.ValidateFiles(context.Background(), files))
}

func postRenderDiagnostics(findings []postrendervalidator.Finding) []diagnosticJSON {
	if len(findings) == 0 {
		return nil
	}
	out := make([]diagnosticJSON, 0, len(findings))
	for _, f := range findings {
		d := diagnosticJSON{File: f.Path, Severity: f.Severity, Code: f.Code, Line: f.Line, Column: f.Column, Message: f.Message}
		d.RuleLocation = f.RuleLocation
		d.AffectedLocation = f.AffectedLocation
		d.BuiltinRule = f.BuiltinRule
		if f.Fix != "" {
			d.Suggestion = &sarifSuggestion{
				Message:  sarifMessage{Text: f.Fix},
				Location: sourceLocation(f.FixPath, f.FixLine, f.FixColumn),
			}
		}
		out = append(out, d)
	}
	return out
}

func runPreRenderValidation(files []string) []diagnosticJSON {
	return preRenderDiagnostics(schemavalidator.ValidateFiles(context.Background(), files))
}

func preRenderDiagnostics(findings []schemavalidator.Finding) []diagnosticJSON {
	if len(findings) == 0 {
		return nil
	}
	out := make([]diagnosticJSON, 0, len(findings))
	for _, f := range findings {
		out = append(out, diagnosticJSON{
			File:              f.Path,
			Severity:          string(f.Severity),
			Code:              f.Code,
			Line:              f.Line,
			Column:            f.Column,
			Message:           f.Message,
			RuleLocation:      f.RuleLocation,
			componentLocation: f.ComponentLocation,
		})
	}
	return out
}

// countRewritten turns a single file's rewritten flag into the count the
// summary reports, so one file reads the same way as a whole folder.
func countRewritten(wrote bool) int {
	if wrote {
		return 1
	}
	return 0
}

// fixConfig holds the repair options and schema scope of a validation run.
type fixConfig struct {
	schemaScope *targetschema.Scope
	// enabled turns on the repair pass.
	enabled bool
	// maxDistance is the largest edit distance accepted for a replacement.
	maxDistance int
}

// loadResults validates YAML content and returns its per-document results. When
// names is non-nil, name references that do not resolve to a resource in the
// workspace are reported as warnings. Diagnostics suppressed by an
// # occ:ignore comment are dropped.
func loadResults(path string, data []byte, names map[string]bool, resolvers ...targetschema.Resolver) ([]clivalidator.DocumentResult, error) {
	var results []clivalidator.DocumentResult
	var err error
	if names != nil {
		results, err = clivalidator.ValidateYAMLWithNames(data, names, resolvers...)
	} else {
		results, err = clivalidator.ValidateYAML(data, resolvers...)
	}
	if err != nil {
		return nil, fmt.Errorf("parsing %s: %w", path, err)
	}

	supp := suppress.New(data)
	for i := range results {
		kept := results[i].Diagnostics[:0]
		for _, d := range results[i].Diagnostics {
			if supp.Suppressed(d.Range.Start.Line, d.Code) {
				continue
			}
			kept = append(kept, d)
		}
		results[i].Diagnostics = kept
	}
	return results, nil
}

// diagnosticsJSON converts per-document results into JSON entries for a file.
func diagnosticsJSON(path string, results []clivalidator.DocumentResult) []diagnosticJSON {
	out := make([]diagnosticJSON, 0, len(results))
	for _, res := range results {
		for _, d := range res.Diagnostics {
			out = append(out, ruleDiagnostic(path, d))
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func ruleDiagnostic(path string, d ruleengine.Diagnostic) diagnosticJSON {
	finding := diagnosticJSON{
		File: path, Severity: severityName(d.Severity), Code: d.Code,
		Line: d.Range.Start.Line, Column: d.Range.Start.Column, Message: d.Message,
	}
	if d.SuggestedReplacement != "" {
		finding.Suggestion = &sarifSuggestion{
			Message:  sarifMessage{Text: fmt.Sprintf("Did you mean %q?", d.SuggestedReplacement)},
			Location: sourceLocation(path, finding.Line, finding.Column),
		}
	}
	return finding
}

// fixFile repairs typos and formatting and replaces the file when its content changes.
func fixFile(path string, original []byte, cfg fixConfig) (fixed []byte, applied []fixer.Applied, skipped []string, wrote bool, err error) {
	supp := suppress.New(original)
	res, err := fixer.Fix(original, fixer.Options{
		MaxDistance: cfg.maxDistance,
		Format:      true,
		Skip:        supp.Suppressed,
	})
	if err != nil {
		// A file that does not parse has no positions to repair; the parse
		// error is reported by the validation pass that follows.
		return original, nil, nil, false, nil
	}
	wrote = !bytes.Equal(res.Data, original)
	if wrote {
		if err := writeFileAtomic(path, res.Data); err != nil {
			return original, nil, nil, false, err
		}
	}
	return res.Data, res.Applied, res.Skipped, wrote, nil
}

// writeFileAtomic resolves symlinks and atomically repairs the resolved target.
// The temporary file is created in the target directory so replacement stays on
// the same filesystem. The target's permissions and input symlinks are preserved.
func writeFileAtomic(path string, content []byte) error {
	resolvedPath, err := filepath.EvalSymlinks(path)
	if err != nil {
		return err
	}
	info, err := os.Stat(resolvedPath)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(resolvedPath), ".riti-fix-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)

	if _, err := tmp.Write(content); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmpName, info.Mode().Perm()); err != nil {
		return err
	}
	return os.Rename(tmpName, resolvedPath)
}

// buildNamesForFile builds a workspace resource-name index for the whole repo
// that contains the given file, so single-file validation can still flag
// references to resources defined in sibling folders. If Git root detection
// fails, it recursively indexes only the file's containing directory.
func buildNamesForFile(file string) map[string]bool {
	dir := filepath.Dir(file)
	root := findRepoRoot(dir)
	names, _ := clivalidator.ResourceNames(root, true)
	return names
}

// findRepoRoot returns the git working-tree root for dir when available;
// otherwise it returns the normalized input directory without walking upward.
func findRepoRoot(dir string) string {
	cmd := exec.Command("git", "-C", dir, "rev-parse", "--show-toplevel")
	if out, err := cmd.Output(); err == nil {
		if root := strings.TrimSpace(string(out)); root != "" {
			return pathutil.Absolute(root)
		}
	}

	abs, err := pathutil.Normalize(dir)
	if err != nil {
		return dir
	}
	return abs
}

// severityName maps a ruleengine severity to its string form.
func severityName(s ruleengine.Severity) string {
	switch s {
	case ruleengine.SeverityError:
		return valueError
	case ruleengine.SeverityWarning:
		return valueWarning
	case ruleengine.SeverityInfo:
		return "info"
	case ruleengine.SeverityHint:
		return "hint"
	default:
		return "unknown"
	}
}

// fileOutcome is the per-file result of analysis, produced without any printing
// so that folder validation can run files in parallel and print them in order.
type fileOutcome struct {
	path         string
	results      []clivalidator.DocumentResult
	fixes        []fixer.Applied
	skipped      []string
	errs         int
	warns        int
	problem      *diagnosticJSON
	isOpenChoreo bool
	// wrote records that this file's content was replaced on disk, so the
	// summary can count the files a -fix run actually rewrote.
	wrote bool
}

// analyzeFile reads, optionally repairs, and validates a single YAML file. It
// performs no output; errors are reported through the outcome. When -fix ran,
// the diagnostics describe the repaired content, so the report shows what is
// left to do.
func analyzeFile(path string, names map[string]bool, cfg fixConfig) fileOutcome {
	out := fileOutcome{path: path}

	var data []byte
	var err error
	if cfg.schemaScope != nil {
		data, _ = cfg.schemaScope.Content(path)
	}
	if data == nil {
		data, err = os.ReadFile(path)
	}
	if err != nil {
		return failedFile(path, "file-read-error", err.Error())
	}
	if !parser.HasOpenChoreoAPIVersion(data) {
		return failedFile(path, "not-openchoreo", "not an OpenRiti resource file: expected an openriti.dev/ or legacy openchoreo.dev/ apiVersion")
	}
	out.isOpenChoreo = true
	if names == nil {
		names = buildNamesForFile(path)
	}

	if cfg.enabled {
		fixed, applied, skipped, wrote, ferr := fixFile(path, data, cfg)
		if ferr != nil {
			out.errs = 1
			out.problem = &diagnosticJSON{File: path, Severity: valueError, Code: "file-write-error", Message: ferr.Error()}
			return out
		}
		out.fixes = applied
		out.skipped = skipped
		out.wrote = wrote
		data = fixed
	}

	results, err := loadResults(path, data, names, cfg.schemaScope)
	if err != nil {
		out.errs = 1
		out.problem = &diagnosticJSON{File: path, Severity: valueError, Code: "yaml-parse-error", Message: err.Error()}
		return out
	}
	out.results = results

	for _, res := range results {
		for _, d := range res.Diagnostics {
			switch d.Severity {
			case ruleengine.SeverityError:
				out.errs++
			case ruleengine.SeverityWarning:
				out.warns++
			}
		}
	}
	return out
}

// collectFolderReport discovers and validates the selected files in stable order.
func collectFolderReport(path string, f validateFlags, cfg fixConfig) ValidationReport {
	report := newValidationReport(path)
	folder := &folderReport{started: time.Now(), workers: f.parallel, verbose: f.verbose}
	report.folder = folder
	files, err := parser.CollectYAMLFiles(path, f.recursive)
	if err != nil {
		report.problem = failedFile(path, "directory-scan-error", err.Error()).problem
		return report
	}
	if len(files) == 0 {
		return report
	}
	folder.timing.scan = time.Since(folder.started)
	start := time.Now()
	names, err := clivalidator.ResourceNames(path, f.recursive)
	if err != nil {
		report.problem = failedFile(path, "resource-index-error", err.Error()).problem
		return report
	}
	folder.resourceNames = len(names)
	folder.timing.index = time.Since(start)
	start = time.Now()
	report.files = parallel.Run(files, f.parallel, func(path string) fileOutcome {
		return safeAnalyze(path, func() fileOutcome { return analyzeFile(path, names, cfg) })
	})
	report.collectRuntimeFindings(files, !f.skipRender)
	folder.timing.validate = time.Since(start)
	return report
}

// Keep pre-render diagnostics where they point to the offending input. Drop
// renderer copies only when the Component, rule location, and failure match.
func withoutReportedPreRenderErrors(rendered, preRender []diagnosticJSON) []diagnosticJSON {
	reported := make(map[renderRuleFailure]bool)
	for _, finding := range preRender {
		if finding.Code == "pre-render-validation-failed" {
			if key, ok := renderFailureKey(finding, finding.componentLocation); ok {
				reported[key] = true
			}
		}
	}
	return slices.DeleteFunc(rendered, func(finding diagnosticJSON) bool {
		if finding.Code != "post-render-error" {
			return false
		}
		key, ok := renderFailureKey(finding, finding.AffectedLocation)
		return ok && reported[key]
	})
}

type renderRuleFailure struct {
	component parser.SourceLocation
	rule      parser.SourceLocation
	detail    string
}

func renderFailureKey(finding diagnosticJSON, component *parser.SourceLocation) (renderRuleFailure, bool) {
	if finding.RuleLocation == nil || component == nil {
		return renderRuleFailure{}, false
	}
	// Pre-render checks evaluate one rule at a time, so their rule index is
	// always zero. The rule location identifies its index in the definition.
	_, indexAndDetail, ok := strings.Cut(finding.Message, "rule[")
	if !ok {
		return renderRuleFailure{}, false
	}
	_, detail, ok := strings.Cut(indexAndDetail, "] ")
	return renderRuleFailure{component: *component, rule: *finding.RuleLocation, detail: detail}, ok
}
