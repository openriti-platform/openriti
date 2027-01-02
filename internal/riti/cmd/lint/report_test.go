// Copyright 2027 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package lint

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/openriti-platform/openriti/tools/language-server/lint/fixer"
	"github.com/openriti-platform/openriti/tools/language-server/lint/parser"
)

type rejectingReportWriter struct {
	needle string
	err    error
	short  bool
	failed bool
}

func (w *rejectingReportWriter) Write(data []byte) (int, error) {
	if strings.Contains(string(data), w.needle) {
		w.failed = true
		if w.short {
			return len(data) / 2, nil
		}
		return 0, w.err
	}
	return len(data), nil
}

func TestTextReportPropagatesWriteErrors(t *testing.T) {
	clean := ValidationReport{target: "workspace", files: []fileOutcome{{path: "valid.yaml"}}, fixHint: "bad.yaml"}
	failed := clean
	failed.files = []fileOutcome{failedFile("bad.yaml", "unknown-field", "unknown field: specc")}
	problem := ValidationReport{problem: failed.files[0].problem}
	folder := clean
	folder.folder = &folderReport{started: time.Now(), workers: 1, verbose: true}
	failedFolder := failed
	failedFolder.folder = folder.folder
	emptyFolder := folder
	emptyFolder.files = nil
	fixed := clean
	fixed.files = []fileOutcome{{
		path: "fixed.yaml", wrote: true,
		fixes:   []fixer.Applied{{Message: "Renamed field", Line: 4}},
		skipped: []string{"ambiguous repair"},
	}}
	preRender := clean
	preRender.preRender = []diagnosticJSON{{
		File: "nested/component.yaml", Line: 4, Column: 3,
		Severity: valueError, Code: "pre-render-validation-failed", Message: "invalid parameters",
		RuleLocation:     &parser.SourceLocation{Path: "type.yaml", Position: parser.Position{Line: 8}},
		AffectedLocation: &parser.SourceLocation{Path: "component.yaml", Position: parser.Position{Line: 1}},
		Suggestion:       &sarifSuggestion{Message: sarifMessage{Text: "fix the parameters"}},
	}}
	postRender := clean
	postRender.postRender = []diagnosticJSON{{
		File: "nested/workload.yaml", Line: 5, Severity: valueError, Code: "image-latest",
		Message: "invalid image", BuiltinRule: true,
	}}

	for _, tc := range []struct {
		name     string
		report   ValidationReport
		stderr   bool
		needle   string
		quiet    bool
		detailed bool
	}{
		{name: "clean summary", report: clean, needle: "Validation passed:"},
		{name: "failed summary", report: failed, needle: "Validation failed:"},
		{name: "repair hint", report: failed, needle: "Hint: try"},
		{name: "empty folder", report: emptyFolder, needle: "No OpenRiti YAML files"},
		{name: "folder index", report: folder, stderr: true, needle: "indexed"},
		{name: "folder banner", report: folder, needle: "Validating"},
		{name: "clean folder summary", report: folder, needle: "Validation passed:"},
		{name: "failed folder summary", report: failedFolder, needle: "Validation failed:"},
		{name: "total timing", report: folder, stderr: true, needle: "Total validation time:"},
		{name: "timing breakdown", report: folder, stderr: true, needle: "[scan"},
		{name: "problem on stderr", report: problem, stderr: true, needle: "YAML VALIDATION"},
		{name: "fix heading", report: fixed, needle: "FIXES"},
		{name: "fix detail", report: fixed, needle: "Renamed field"},
		{name: "skipped fix", report: fixed, needle: "Skipped ambiguous repair"},
		{name: "YAML heading", report: failed, needle: "YAML VALIDATION"},
		{name: "finding location", report: failed, needle: "ERROR"},
		{name: "finding code", report: failed, needle: "[unknown-field]", detailed: true},
		{name: "finding message", report: failed, needle: "Unknown field"},
		{name: "pre-render heading", report: preRender, needle: "PRE-RENDER VALIDATION"},
		{name: "rule location", report: preRender, needle: "Rule defined at:"},
		{name: "affected component", report: preRender, needle: "Affected Component:"},
		{name: "finding hint", report: preRender, needle: "Hint: Fix"},
		{name: "post-render heading", report: postRender, needle: "POST-RENDER VALIDATION"},
		{name: "built-in rule", report: postRender, needle: "Rule: built-in"},
		{name: "violating input", report: postRender, needle: "Violating input:"},
		{name: "quiet findings", report: failed, needle: "YAML VALIDATION", quiet: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			writeErr := errors.New("report destination rejected write")
			rejected := &rejectingReportWriter{needle: tc.needle, err: writeErr}
			stdout, stderr := io.Writer(rejected), io.Discard
			if tc.stderr {
				stdout, stderr = io.Discard, rejected
			}
			err := tc.report.writeText(stdout, stderr, tc.quiet, tc.detailed)
			if !rejected.failed {
				t.Fatalf("report never wrote the selected output %q", tc.needle)
			}
			if !errors.Is(err, writeErr) {
				t.Errorf("error = %v, want underlying write error %v", err, writeErr)
			}
		})
	}
}

func TestWriteTextRejectsShortWrites(t *testing.T) {
	writer := &rejectingReportWriter{short: true}
	err := (ValidationReport{}).WriteText(writer, io.Discard)
	if !errors.Is(err, io.ErrShortWrite) {
		t.Fatalf("error = %v, want %v", err, io.ErrShortWrite)
	}
}

func TestTextReportReturnsFirstWriteError(t *testing.T) {
	first := errors.New("first failure")
	second := errors.New("second failure")
	stdout := &rejectingReportWriter{err: second}
	stderr := &rejectingReportWriter{err: first}
	report := ValidationReport{files: []fileOutcome{{path: "valid.yaml"}}, folder: &folderReport{verbose: true}}
	if err := report.WriteText(stdout, stderr); !errors.Is(err, first) {
		t.Fatalf("error = %v, want first write failure %v", err, first)
	}
	if stdout.failed {
		t.Fatal("continued writing after the stderr failure")
	}
}

func TestTextReportSuccessfulWritesPreserveStatus(t *testing.T) {
	failed := ValidationReport{files: []fileOutcome{failedFile("bad.yaml", "unknown-field", "unknown field: specc")}}
	for _, tc := range []struct {
		name   string
		report ValidationReport
		quiet  bool
		want   error
		output string
	}{
		{name: "clean", output: "Validation passed: 0 warning(s)\n"},
		{name: "findings", report: failed, want: ErrFindings, output: "Validation failed: 1 error(s), 0 warning(s)"},
		{name: "quiet findings", report: failed, quiet: true, want: ErrFindings, output: "YAML VALIDATION"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			if err := tc.report.writeText(&stdout, &stderr, tc.quiet, false); !errors.Is(err, tc.want) {
				t.Fatalf("error = %v, want %v", err, tc.want)
			}
			if !strings.Contains(stdout.String(), tc.output) || stderr.Len() != 0 {
				t.Fatalf("stdout=%q stderr=%q", stdout.String(), stderr.String())
			}
		})
	}
	for _, warnings := range []int{0, 1} {
		report := ValidationReport{files: []fileOutcome{{warns: warnings}}}
		stdout, stderr := &rejectingReportWriter{err: io.ErrClosedPipe}, &rejectingReportWriter{err: io.ErrClosedPipe}
		if err := report.writeText(stdout, stderr, true, false); err != nil || stdout.failed || stderr.failed {
			t.Fatalf("quiet report with %d warnings wrote output or returned an error: %v", warnings, err)
		}
	}
}
