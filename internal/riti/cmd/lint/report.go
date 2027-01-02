// Copyright 2026 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package lint

import (
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"sigs.k8s.io/yaml"

	"github.com/openriti-platform/openriti/tools/language-server/lint/fixer"
	"github.com/openriti-platform/openriti/tools/language-server/lint/parser"
	"github.com/openriti-platform/openriti/tools/language-server/lint/ruleengine/template"
)

// diagnosticJSON is the internal machine-readable form of a single validation
// issue, converted into the report structure before printing.
type diagnosticJSON struct {
	File              string `json:"file"`
	Severity          string `json:"severity"`
	Code              string `json:"code"`
	Line              int    `json:"line"`
	Column            int    `json:"column"`
	Message           string `json:"message"`
	Suggestion        *sarifSuggestion
	RuleLocation      *parser.SourceLocation
	AffectedLocation  *parser.SourceLocation
	componentLocation *parser.SourceLocation
	BuiltinRule       bool
}

// sarifLog is the top-level structured report object.
type sarifLog struct {
	LinterVersion string     `json:"linter_version"`
	SchemaVersion string     `json:"schema_version"`
	Runs          []sarifRun `json:"runs"`
}

type sarifRun struct {
	Tool    sarifTool     `json:"tool"`
	Results []sarifResult `json:"results"`
	// Fixes lists the repairs -fix applied, omitted when none were made.
	Fixes []fixReport `json:"fixes,omitempty"`
}

// fixReport is one repair applied by -fix, as printed in the JSON report.
type fixReport struct {
	URI     string `json:"uri"`
	Code    string `json:"code"`
	Message string `json:"message"`
	From    string `json:"from,omitempty"`
	To      string `json:"to,omitempty"`
	Line    int    `json:"line,omitempty"`
	Column  int    `json:"column,omitempty"`
}

// fixReports converts the repairs of one file into report entries.
func fixReports(path string, applied []fixer.Applied) []fixReport {
	if len(applied) == 0 {
		return nil
	}
	out := make([]fixReport, 0, len(applied))
	for _, a := range applied {
		out = append(out, fixReport{
			URI:     path,
			Code:    a.Code,
			Message: a.Message,
			From:    a.From,
			To:      a.To,
			Line:    a.Line,
			Column:  a.Column,
		})
	}
	return out
}

type sarifTool struct {
	Driver sarifDriver `json:"driver"`
}

type sarifDriver struct {
	Name string `json:"name"`
}

type sarifResult struct {
	RuleID           string           `json:"ruleId"`
	Level            string           `json:"level"`
	Message          sarifMessage     `json:"message"`
	Locations        []sarifLocation  `json:"locations"`
	Suggestion       *sarifSuggestion `json:"suggestion,omitempty"`
	RelatedLocations []sarifLocation  `json:"relatedLocations,omitempty"`
}

type sarifSuggestion struct {
	Message  sarifMessage  `json:"message"`
	Location sarifLocation `json:"location"`
}

type sarifMessage struct {
	Text string `json:"text"`
}

type sarifLocation struct {
	PhysicalLocation sarifPhysicalLocation `json:"physicalLocation"`
	Message          *sarifMessage         `json:"message,omitempty"`
}

type sarifPhysicalLocation struct {
	ArtifactLocation sarifArtifactLocation `json:"artifactLocation"`
	Region           *sarifRegion          `json:"region,omitempty"`
}

type sarifArtifactLocation struct {
	URI string `json:"uri"`
}

type sarifRegion struct {
	StartLine   int `json:"startLine"`
	StartColumn int `json:"startColumn"`
}

func buildSARIF(data []diagnosticJSON, fixes []fixReport, schemaVersion string) sarifLog {
	results := make([]sarifResult, 0, len(data))
	for _, d := range data {
		result := sarifResult{
			RuleID:     d.Code,
			Level:      sarifLevel(d.Severity),
			Message:    sarifMessage{Text: d.Message},
			Locations:  []sarifLocation{sourceLocation(d.File, d.Line, d.Column)},
			Suggestion: d.Suggestion,
		}
		if d.RuleLocation != nil && d.RuleLocation.Path != "" {
			loc := sourceLocation(d.RuleLocation.Path, d.RuleLocation.Line, d.RuleLocation.Column)
			loc.Message = &sarifMessage{Text: "Rule definition"}
			result.RelatedLocations = append(result.RelatedLocations, loc)
		}
		if d.AffectedLocation != nil && d.AffectedLocation.Path != "" {
			loc := sourceLocation(d.AffectedLocation.Path, d.AffectedLocation.Line, d.AffectedLocation.Column)
			loc.Message = &sarifMessage{Text: "Affected Component"}
			result.RelatedLocations = append(result.RelatedLocations, loc)
		}
		results = append(results, result)
	}
	return sarifLog{
		LinterVersion: linterVersion(),
		SchemaVersion: "openchoreo " + schemaVersion,
		Runs: []sarifRun{{
			Tool:    sarifTool{Driver: sarifDriver{Name: "occ linter"}},
			Results: results,
			Fixes:   fixes,
		}},
	}
}

func sourceLocation(file string, line, column int) sarifLocation {
	location := sarifLocation{PhysicalLocation: sarifPhysicalLocation{ArtifactLocation: sarifArtifactLocation{URI: file}}}
	if line > 0 && column > 0 {
		location.PhysicalLocation.Region = &sarifRegion{StartLine: line, StartColumn: column}
	}
	return location
}

// sarifLevel maps a diagnostic severity to a SARIF result level.
func sarifLevel(sev string) string {
	switch sev {
	case valueError, valueWarning:
		return sev
	case "info", "hint":
		return "note"
	default:
		return "note"
	}
}

func printFixes(w io.Writer, files []fileOutcome, detailed bool) {
	headerPrinted := false
	for _, file := range files {
		if len(file.fixes) == 0 && len(file.skipped) == 0 {
			continue
		}
		if !headerPrinted {
			fmt.Fprintln(w, "FIXES")
			headerPrinted = true
		}
		for _, fix := range file.fixes {
			fmt.Fprintf(w, "  %-5s %s  %s\n", "OK", textLocation(file.path, fix.Line, fix.Column, detailed), fix.Message)
		}
		for _, reason := range file.skipped {
			fmt.Fprintf(w, "  %-5s %s  Skipped %s\n", "WARN", textLocation(file.path, 0, 0, detailed), reason)
		}
	}
	if headerPrinted {
		fmt.Fprintln(w)
	}
}

// phaseTiming holds the wall-clock time spent in each phase of a folder run.
// The phases add up to roughly the total run time and let the parallel
// validation slice be compared directly across worker counts.
type phaseTiming struct {
	scan     time.Duration // folder walk + apiVersion gate (reads every file)
	index    time.Duration // cross-file reference map (reads every file again)
	validate time.Duration // parallel.Run analysis pool
	print    time.Duration // ordered result printing
}

// fmtMs renders a duration for the phase breakdown: whole milliseconds for
// phases of 1ms or more (e.g. "80ms", "1.452s") and a µs/duration string for
// anything under a millisecond so fast phases stay visible.
func fmtMs(d time.Duration) string {
	if d < time.Millisecond {
		return d.String()
	}
	return d.Round(time.Millisecond).String()
}

// breakdown formats a machine-friendly one-line summary of the phase timing.
func (p phaseTiming) breakdown() string {
	return fmt.Sprintf("[scan %s | index %s | validate %s | print %s]",
		fmtMs(p.scan), fmtMs(p.index), fmtMs(p.validate), fmtMs(p.print))
}

// ValidationReport contains collected findings and the information needed to
// present them. Its formatters do not read or validate the input again.
type ValidationReport struct {
	target        string
	schemaVersion string
	files         []fileOutcome
	problem       *diagnosticJSON
	preRender     []diagnosticJSON
	postRender    []diagnosticJSON
	folder        *folderReport
	fixHint       string
}

type folderReport struct {
	started       time.Time
	timing        phaseTiming
	workers       int
	resourceNames int
	verbose       bool
}

func newValidationReport(path string) ValidationReport {
	return ValidationReport{target: path, schemaVersion: template.CurrentVersion(), fixHint: "<folder path>"}
}

func failedFile(path, code, message string) fileOutcome {
	return fileOutcome{
		path: path, errs: 1,
		problem: &diagnosticJSON{File: path, Severity: valueError, Code: code, Message: message},
	}
}

func (r *ValidationReport) collectRuntimeFindings(files []string, render bool) {
	r.preRender = runPreRenderValidation(files)
	if render {
		r.postRender = withoutReportedPreRenderErrors(runPostRenderValidation(files), r.preRender)
	}
}

type reportTotals struct {
	errors, warnings, failed, rewritten int
}

func (r ValidationReport) totals() reportTotals {
	var totals reportTotals
	if r.problem != nil {
		totals.errors = 1
		return totals
	}
	failed := make(map[string]bool)
	for _, file := range r.files {
		totals.errors += file.errs
		totals.warnings += file.warns
		totals.rewritten += countRewritten(file.wrote)
		if file.errs > 0 {
			failed[file.path] = true
		}
	}
	for _, findings := range [][]diagnosticJSON{r.preRender, r.postRender} {
		for _, finding := range findings {
			switch finding.Severity {
			case valueError:
				totals.errors++
				failed[finding.File] = true
			case valueWarning:
				totals.warnings++
			}
		}
	}
	totals.failed = len(failed)
	return totals
}

func (r ValidationReport) yamlFindings() []diagnosticJSON {
	var findings []diagnosticJSON
	if r.problem != nil {
		findings = append(findings, *r.problem)
	}
	for _, file := range r.files {
		if file.problem != nil {
			findings = append(findings, *file.problem)
		}
		findings = append(findings, diagnosticsJSON(file.path, file.results)...)
	}
	return findings
}

func (r ValidationReport) write(format outputFormat, quiet, verbose bool, stdout, stderr io.Writer) error {
	if format == outputText {
		return r.writeText(stdout, stderr, quiet, verbose && !quiet)
	}

	hasErrors := r.totals().errors > 0
	if quiet && !hasErrors {
		return nil
	}

	findings := r.yamlFindings()
	findings = append(findings, r.preRender...)
	findings = append(findings, r.postRender...)
	var fixes []fixReport
	if quiet {
		findings = slices.DeleteFunc(findings, func(finding diagnosticJSON) bool {
			return finding.Severity != valueError
		})
	} else {
		for _, file := range r.files {
			fixes = append(fixes, fixReports(file.path, file.fixes)...)
		}
	}

	data, err := json.MarshalIndent(buildSARIF(findings, fixes, r.schemaVersion), "", "  ")
	if err == nil && format == outputYAML {
		data, err = yaml.JSONToYAML(data)
	}
	if err != nil {
		return fmt.Errorf("encoding %s validation report: %w", format, err)
	}
	if format == outputJSON {
		data = append(data, '\n')
	}
	if _, err = stdout.Write(data); err != nil {
		return fmt.Errorf("writing %s validation report: %w", format, err)
	}
	if hasErrors {
		return ErrFindings
	}
	return nil
}

// WriteText renders the report for terminal users and returns its validation
// status. It is shared by riti lint and the apply preflight.
func (r ValidationReport) WriteText(stdout, stderr io.Writer) error {
	return r.writeText(stdout, stderr, false, true)
}

// textReportWriter records the first error across both report streams and
// prevents further writes after it, including writes made by text helpers.
type textReportWriter struct {
	writer io.Writer
	err    *error
}

func (w textReportWriter) Write(data []byte) (int, error) {
	if *w.err != nil {
		return 0, *w.err
	}
	n, err := w.writer.Write(data)
	if err == nil && n < len(data) {
		err = io.ErrShortWrite
	}
	if err != nil {
		*w.err = err
	}
	return n, err
}

func (r ValidationReport) writeText(stdout, stderr io.Writer, quiet, detailed bool) (err error) {
	totals := r.totals()
	if quiet && totals.errors == 0 {
		return nil
	}

	var writeErr error
	stdout = textReportWriter{writer: stdout, err: &writeErr}
	stderr = textReportWriter{writer: stderr, err: &writeErr}
	defer func() {
		if writeErr != nil {
			err = fmt.Errorf("writing text validation report: %w", writeErr)
		}
	}()

	yamlFindings := r.yamlFindings()
	if r.problem != nil {
		printTextSection(stderr, "YAML VALIDATION", yamlFindings, false, quiet, detailed)
		return ErrFindings
	}

	start := time.Now()
	if folder := r.folder; folder != nil && !quiet {
		if len(r.files) == 0 {
			fmt.Fprintf(stdout, "No OpenRiti YAML files found in %s\n", r.target)
			return nil
		}
		if folder.verbose {
			fmt.Fprintf(stderr, "indexed %d resource name(s) in %s\n", folder.resourceNames, r.target)
		}
		fmt.Fprintf(stdout, "Validating %d YAML file(s) in %s\n\n", len(r.files), r.target)
	}

	if !quiet {
		printFixes(stdout, r.files, detailed)
	}
	printTextSection(stdout, "YAML VALIDATION", yamlFindings, false, quiet, detailed)
	printTextSection(stdout, "PRE-RENDER VALIDATION", r.preRender, true, quiet, detailed)
	printTextSection(stdout, "POST-RENDER VALIDATION", r.postRender, true, quiet, detailed)
	if quiet {
		return ErrFindings
	}

	var note string
	if totals.rewritten > 0 {
		note = fmt.Sprintf(" (%d file(s) rewritten)", totals.rewritten)
	}
	if folder := r.folder; folder != nil {
		if totals.errors > 0 {
			fmt.Fprintf(stdout, "Validation failed: %d file(s) with issues, %d error(s), %d warning(s) across %d file(s)%s\n",
				totals.failed, totals.errors, totals.warnings, len(r.files), note)
		} else {
			fmt.Fprintf(stdout, "Validation passed: %d file(s), %d warning(s)%s\n", len(r.files), totals.warnings, note)
		}
		timing := folder.timing
		timing.print = time.Since(start)
		fmt.Fprintf(stderr, "Total validation time: %s (%d workers)\n", time.Since(folder.started).Round(time.Millisecond), folder.workers)
		fmt.Fprintln(stderr, timing.breakdown())
	} else if totals.errors > 0 {
		fmt.Fprintf(stdout, "Validation failed: %d error(s), %d warning(s)%s\n", totals.errors, totals.warnings, note)
		fmt.Fprintf(stdout, "Hint: try 'riti lint -fix %s'\n", r.fixHint)
	} else {
		fmt.Fprintf(stdout, "Validation passed: %d warning(s)%s\n", totals.warnings, note)
	}
	if totals.errors > 0 {
		return ErrFindings
	}
	return nil
}

func printTextSection(w io.Writer, title string, findings []diagnosticJSON, multiline, quiet, detailed bool) {
	printed := false
	for _, finding := range findings {
		if quiet && finding.Severity != valueError {
			continue
		}
		if !printed {
			fmt.Fprintln(w, title)
		} else if multiline {
			fmt.Fprintln(w)
		}
		printTextFinding(w, finding, multiline, detailed)
		printed = true
	}
	if printed {
		fmt.Fprintln(w)
	}
}

const findingIndent = "        "

func printTextFinding(w io.Writer, d diagnosticJSON, multiline, detailed bool) {
	severity := strings.ToUpper(d.Severity)
	if d.Severity == valueWarning {
		severity = "WARN"
	}
	fmt.Fprintf(w, "  %-5s %s", severity, textLocation(d.File, d.Line, d.Column, detailed))
	if detailed && d.Code != "" {
		fmt.Fprintf(w, " [%s]", d.Code)
	}
	separator := "  "
	if multiline {
		separator = "\n" + findingIndent
	}
	message := d.Message
	if !detailed {
		message = compactMessage(d)
	}
	fmt.Fprintln(w, separator+strings.ReplaceAll(message, "\n", "\n"+findingIndent))
	if d.RuleLocation != nil && d.RuleLocation.Path != "" {
		fmt.Fprintf(w, "%sRule defined at: %s\n", findingIndent, relatedTextLocation(*d.RuleLocation, detailed))
	} else if d.BuiltinRule {
		fmt.Fprintf(w, "%sRule: built-in (%s)\n", findingIndent, d.Code)
	}
	if d.AffectedLocation != nil && d.AffectedLocation.Path != "" {
		fmt.Fprintf(w, "%sAffected Component: %s\n", findingIndent, relatedTextLocation(*d.AffectedLocation, detailed))
	}
	// The heading stays short. Show the full input path on its own line when
	// the finding points at input and that path contains more than a filename.
	if (d.BuiltinRule || d.RuleLocation != nil && d.AffectedLocation == nil) && !detailed && d.File != filepath.Base(d.File) {
		loc := parser.SourceLocation{Path: d.File, Position: parser.Position{Line: d.Line, Column: d.Column}}
		fmt.Fprintf(w, "%sViolating input: %s\n", findingIndent, relatedTextLocation(loc, detailed))
	}
	if d.Suggestion != nil {
		hint := d.Suggestion.Message.Text
		if !detailed {
			hint = sentenceCase(hint)
		}
		fmt.Fprintf(w, "%sHint: %s\n", findingIndent, strings.ReplaceAll(hint, "\n", "\n"+findingIndent))
	}
}

func relatedTextLocation(loc parser.SourceLocation, detailed bool) string {
	if !detailed {
		loc.Column = 0
	}
	return textLocation(loc.Path, loc.Line, loc.Column, true)
}

func textLocation(path string, line, column int, detailed bool) string {
	if !detailed && path != "" {
		path = filepath.Base(path)
	}
	if line <= 0 {
		return path
	}
	if detailed && column > 0 {
		return fmt.Sprintf("%s:%d:%d", path, line, column)
	}
	return fmt.Sprintf("%s:%d", path, line)
}

// The renderer includes the CEL expression before the user-authored policy
// message. Keep the full diagnostic for verbose and structured output.
var ruleFailurePrefix = regexp.MustCompile(`^(?:component type validation failed: )?rule\[\d+\] "(?:[^"\\]|\\.)*" evaluated to false: `)

func compactMessage(d diagnosticJSON) string {
	message := d.Message
	switch d.Code {
	case "unknown-field":
		if field, ok := strings.CutPrefix(message, "unknown field: "); ok {
			return fmt.Sprintf("Unknown field %q", field)
		}
	case "pre-render-validation-failed", "post-render-error":
		// Keep compound errors intact so each failed expression stays attributable.
		if !strings.Contains(message, "\n") {
			if prefix := ruleFailurePrefix.FindString(message); prefix != "" && len(prefix) < len(message) {
				message = message[len(prefix):]
			}
		}
	}
	return sentenceCase(message)
}

func sentenceCase(message string) string {
	firstWord, _, _ := strings.Cut(message, " ")
	if firstWord == "" || strings.ContainsAny(firstWord, "./[") {
		return message
	}
	first, size := utf8.DecodeRuneInString(message)
	return string(unicode.ToUpper(first)) + message[size:]
}
