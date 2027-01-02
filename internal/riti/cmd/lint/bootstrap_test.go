// Copyright 2025 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package lint_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestLintDoesNotBootstrapContext pins the property that makes the linter usable
// in CI and in a container: `riti lint` validates local files and nothing else, so
// it must not try to set up an OpenChoreo context first.
//
// riti bootstraps a context for commands that talk to a control plane, which
// means writing $HOME/.openriti/config and usually stopping to log in. Forcing
// that on validation would break the two places a linter matters most: a
// pre-commit hook and a clean CI job, neither of which has a context. The
// SkipContextBootstrapAnnotation is what suppresses it, and this is the test that
// would notice if that annotation stopped working.
func TestLintDoesNotBootstrapContext(t *testing.T) {
	home := t.TempDir()
	dir := t.TempDir()
	writeFixture(t, dir, "valid.yaml", validComponent)

	t.Setenv("HOME", home)
	// Point the linter's own template-version store somewhere disposable too,
	// so the test never reads or writes the developer's real config.
	t.Setenv("OPENCHOREO_TOOLKIT_CONFIG", filepath.Join(t.TempDir(), "config.json"))

	code, stdout, stderr := runCLI(t, "lint", filepath.Join(dir, "valid.yaml"))
	if code != 0 {
		t.Fatalf("exit %d, want 0 for a valid resource\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
	}

	// The strongest form of the assertion: nothing at all was created under HOME.
	if _, err := os.Stat(filepath.Join(home, ".openriti")); !os.IsNotExist(err) {
		t.Fatalf("riti lint created a context directory on a clean machine (stat err = %v)", err)
	}
	entries, err := os.ReadDir(home)
	if err != nil {
		t.Fatalf("read HOME: %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("riti lint wrote into HOME: %v", entries)
	}
}

// TestLintExitCodes pins the three-way contract that CI gates depend on: 0 for a
// clean resource, 1 for findings, 2 for a usage error. Collapsing 1 and 2 - which
// an unstructured exit does - makes "the linter found problems" and "you typed
// the command wrong" indistinguishable to a pipeline.
func TestLintExitCodes(t *testing.T) {
	dir := t.TempDir()
	writeFixture(t, dir, "valid.yaml", validComponent)
	writeFixture(t, dir, "invalid.yaml", invalidComponent)

	tests := []struct {
		name string
		args []string
		want int
	}{
		{"clean", []string{"lint", filepath.Join(dir, "valid.yaml")}, 0},
		{"findings", []string{"lint", filepath.Join(dir, "invalid.yaml")}, 1},
		{"usage error", []string{"lint", "--recursive"}, 2},
		{"unknown flag", []string{"lint", "--nope", filepath.Join(dir, "valid.yaml")}, 2},
		{"removed short flag", []string{"lint", "-d", dir}, 2},
		{"removed single dash detect", []string{"lint", "-detect", dir}, 2},
		{"removed long detect", []string{"lint", "--detect", dir}, 2},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("OPENCHOREO_TOOLKIT_CONFIG", filepath.Join(t.TempDir(), "config.json"))
			code, stdout, stderr := runCLI(t, tc.args...)
			if code != tc.want {
				t.Fatalf("riti %v exited %d, want %d\nstdout:\n%s\nstderr:\n%s",
					tc.args, code, tc.want, stdout, stderr)
			}
		})
	}
}

func TestLintDirectoryDefaults(t *testing.T) {
	dir := t.TempDir()
	home := authenticatedHome(t)
	t.Setenv("OPENCHOREO_TOOLKIT_CONFIG", filepath.Join(t.TempDir(), "config.json"))

	writeFixture(t, dir, "valid.yaml", validComponent)
	writeFixture(t, dir, "vali", validComponent)
	folder := filepath.Join(dir, "validate")
	nested := filepath.Join(folder, "nested")
	if err := os.MkdirAll(nested, 0o700); err != nil {
		t.Fatal(err)
	}
	writeFixture(t, nested, "invalid.yaml", invalidComponent)

	tests := []struct {
		name        string
		args        []string
		code        int
		findsNested bool
	}{
		{name: "bare", code: 1, findsNested: true},
		{name: "dot", args: []string{"."}, code: 1, findsNested: true},
		{name: "explicit folder named validate", args: []string{"./validate"}, code: 1, findsNested: true},
		{name: "explicit file named vali", args: []string{"./vali"}},
		{name: "short recursive", args: []string{"-r", "./validate"}, code: 1, findsNested: true},
		{name: "long recursive", args: []string{"--recursive", "./validate"}, code: 1, findsNested: true},
		{name: "single dash recursive", args: []string{"-recursive", "./validate"}, code: 1, findsNested: true},
		{name: "batch stays at top level", args: []string{"--batch", "."}, code: 1},
		{name: "explicit recursive false", args: []string{"--recursive=false", "."}, code: 2},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			code, stdout, stderr := runCLIAt(t, dir, home, append([]string{"lint"}, tc.args...)...)
			if code != tc.code || strings.Contains(stdout, "must consist of lowercase alphanumeric characters") != tc.findsNested {
				t.Fatalf("exit %d, want %d, nested finding want %t\nstdout:\n%s\nstderr:\n%s", code, tc.code, tc.findsNested, stdout, stderr)
			}
		})
	}
}

func TestLintHelpAndAuthentication(t *testing.T) {
	dir, home := t.TempDir(), t.TempDir()
	writeFixture(t, dir, "invalid.yaml", invalidComponent)
	configPath := filepath.Join(dir, "template-config.json")
	t.Setenv("OPENCHOREO_TOOLKIT_CONFIG", configPath)
	t.Setenv("OCC_TEST_PANIC", "validation should not start")

	for _, spelling := range []string{"--help", "--h", "-h", "help"} {
		t.Run(spelling, func(t *testing.T) {
			code, stdout, stderr := runCLIAt(t, dir, home, "lint", spelling)
			if code != 0 || stderr != "" || !strings.Contains(stdout, "Usage:") || strings.Contains(stdout, "must consist of lowercase alphanumeric characters") {
				t.Fatalf("help exited %d\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
			}
		})
	}
	for _, args := range [][]string{{"lint", "vali", "invalid.yaml"}, {"lint", "validate", "--help"}} {
		t.Run(strings.Join(args[1:], " "), func(t *testing.T) {
			code, stdout, stderr := runCLIAt(t, dir, home, args...)
			if code != 2 || !strings.Contains(stderr, "has been removed") || !strings.Contains(stderr, "riti lint <path>") {
				t.Fatalf("retired command exited %d\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
			}
		})
	}
	for _, args := range [][]string{{"lint"}, {"lint", "./invalid.yaml"}} {
		code, stdout, stderr := runCLIAt(t, dir, home, args...)
		if code != 1 || stdout != "" || !strings.Contains(stderr, "Authentication required") {
			t.Fatalf("unauthenticated %v exited %d\nstdout:\n%s\nstderr:\n%s", args, code, stdout, stderr)
		}
	}
	for _, path := range []string{filepath.Join(home, ".openriti"), configPath} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("unexpected configuration at %s: %v", path, err)
		}
	}
}
