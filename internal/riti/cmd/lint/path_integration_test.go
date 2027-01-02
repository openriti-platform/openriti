// Copyright 2026 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package lint_test

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestCLIPathsWithSpacesUnicodeAndPercent(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "project 日本語 # %20")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	writeFixture(t, dir, "valid #%.yaml", validComponent)
	home := authenticatedHome(t)
	for _, relative := range []bool{false, true} {
		file := filepath.Join(dir, "valid #%.yaml")
		if relative {
			var err error
			file, err = filepath.Rel(root, file)
			if err != nil {
				t.Fatal(err)
			}
		}
		cmd := exec.Command(binPath, "lint", "-p", "1", file)
		cmd.Dir = root
		cmd.Env = append(os.Environ(), "HOME="+home, "USERPROFILE="+home, "NO_COLOR=1")
		output, err := cmd.CombinedOutput()
		if err != nil || !strings.Contains(string(output), "Validation passed") {
			t.Fatalf("relative=%v: %v\n%s", relative, err, output)
		}
	}
}

func TestSingleFileReferenceIndexScope(t *testing.T) {
	// Keep fixture initialization and CLI children independent of the caller's Git repository.
	for _, name := range []string{"GIT_DIR", "GIT_WORK_TREE"} {
		t.Setenv(name, "")
		if err := os.Unsetenv(name); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		name          string
		repository    bool
		definitionDir string
		wantMissing   bool
	}{
		{"outside Git resolves descendants", false, filepath.Join("project", "types"), false},
		{"outside Git ignores unrelated siblings", false, "unrelated", true},
		{"Git resolves repository siblings", true, "platform", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, home := t.TempDir(), authenticatedHome(t)
			t.Setenv("GIT_CEILING_DIRECTORIES", filepath.Dir(root))
			if tc.repository {
				if output, err := exec.Command("git", "init", "-q", root).CombinedOutput(); err != nil {
					t.Fatalf("initialize repository: %v\n%s", err, output)
				}
			}
			project := filepath.Join(root, "project")
			definitions := filepath.Join(root, tc.definitionDir)
			for _, dir := range []string{project, definitions} {
				if err := os.MkdirAll(dir, 0o700); err != nil {
					t.Fatal(err)
				}
			}
			writeFixture(t, project, "component.yaml", strings.Replace(validComponent, "deployment/service", "deployment/index-scope-service", 1))
			writeFixture(t, definitions, "type.yaml", `apiVersion: openriti.dev/v1alpha1
kind: ClusterComponentType
metadata:
  name: index-scope-service
spec:
  workloadType: deployment
`)
			argument := filepath.Join("project", "component.yaml")
			code, stdout, stderr := runCLIAt(t, root, home, "lint", argument, "-ojson")
			if code != 0 || !json.Valid([]byte(stdout)) {
				t.Fatalf("exit=%d\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
			}
			missing := strings.Contains(stdout, `"ruleId": "location-not-found"`)
			if missing != tc.wantMissing {
				t.Errorf("location-not-found = %v, want %v\n%s", missing, tc.wantMissing, stdout)
			}
		})
	}
}

func TestLintFixPreservesFileTargets(t *testing.T) {
	for _, kind := range []string{"regular", "absolute symlink", "relative symlink", "symlink chain"} {
		t.Run(kind, func(t *testing.T) {
			root, home := t.TempDir(), authenticatedHome(t)
			if output, err := exec.Command("git", "init", "-q", root).CombinedOutput(); err != nil {
				t.Fatalf("initialize fixture: %v\n%s", err, output)
			}
			targetDir := filepath.Join(root, "targets")
			inputDir := filepath.Join(root, "inputs")
			middleDir := filepath.Join(root, "links")
			for _, dir := range []string{targetDir, inputDir, middleDir} {
				if err := os.Mkdir(dir, 0o700); err != nil {
					t.Fatal(err)
				}
			}
			writeFixture(t, targetDir, "component.yaml", typoComponent)
			target := filepath.Join(targetDir, "component.yaml")
			if runtime.GOOS != "windows" {
				if err := os.Chmod(target, 0o640); err != nil {
					t.Fatal(err)
				}
			}
			before, err := os.Stat(target)
			if err != nil {
				t.Fatal(err)
			}

			input := target
			links := make(map[string]string)
			if kind != "regular" {
				input = filepath.Join(inputDir, "component.yaml")
				destination := target
				if kind == "symlink chain" {
					middle := filepath.Join(middleDir, "component.yaml")
					makeRepairSymlink(t, filepath.Join("..", "targets", "component.yaml"), middle)
					links[middle] = filepath.Join("..", "targets", "component.yaml")
					destination = middle
				}
				if kind != "absolute symlink" {
					destination, err = filepath.Rel(inputDir, destination)
					if err != nil {
						t.Fatal(err)
					}
				}
				makeRepairSymlink(t, destination, input)
				links[input] = destination
			}
			argument, err := filepath.Rel(root, input)
			if err != nil {
				t.Fatal(err)
			}
			code, stdout, stderr := runCLIAt(t, root, home, "lint", "--fix", argument, "-ojson")
			if code != 0 {
				t.Fatalf("exit %d, want 0\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
			}
			var report struct {
				Runs []struct {
					Fixes []struct {
						URI string `json:"uri"`
					} `json:"fixes"`
				} `json:"runs"`
			}
			if err := json.Unmarshal([]byte(stdout), &report); err != nil {
				t.Fatalf("decode fix report: %v\n%s", err, stdout)
			}
			if len(report.Runs) != 1 || len(report.Runs[0].Fixes) == 0 {
				t.Fatalf("expected applied repairs: %s", stdout)
			}
			for _, fix := range report.Runs[0].Fixes {
				if fix.URI != argument {
					t.Errorf("reported path %q, want original input %q", fix.URI, argument)
				}
			}
			assertRepairSymlinks(t, links)
			data, err := os.ReadFile(target)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(data), "componentTyp:") || !strings.Contains(string(data), "componentType:") {
				t.Errorf("target was not repaired:\n%s", data)
			}
			after, err := os.Stat(target)
			if err != nil {
				t.Fatal(err)
			}
			if runtime.GOOS != "windows" && after.Mode().Perm() != before.Mode().Perm() {
				t.Errorf("target permissions = %v, want %v", after.Mode().Perm(), before.Mode().Perm())
			}
			assertNoRepairTemps(t, targetDir, inputDir, middleDir)
		})
	}
}

func TestLintFixRejectsBrokenSymlinks(t *testing.T) {
	for _, kind := range []string{"dangling", "loop"} {
		t.Run(kind, func(t *testing.T) {
			root, home := t.TempDir(), authenticatedHome(t)
			writeFixture(t, root, "unchanged.yaml", typoComponent)
			links := map[string]string{filepath.Join(root, "input.yaml"): "missing.yaml"}
			if kind == "loop" {
				links[filepath.Join(root, "input.yaml")] = "middle.yaml"
				links[filepath.Join(root, "middle.yaml")] = "input.yaml"
			}
			for link, destination := range links {
				makeRepairSymlink(t, destination, link)
			}
			code, stdout, stderr := runCLIAt(t, root, home, "lint", "--fix", "input.yaml", "-ojson")
			if code != 1 || !json.Valid([]byte(stdout)) || !strings.Contains(stdout, `"ruleId": "file-read-error"`) ||
				!strings.Contains(stdout, `"uri": "input.yaml"`) {
				t.Fatalf("expected a source-located read error: exit=%d\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
			}
			assertRepairSymlinks(t, links)
			data, err := os.ReadFile(filepath.Join(root, "unchanged.yaml"))
			if err != nil || string(data) != typoComponent {
				t.Fatalf("failed repair changed another file: %s, %v", data, err)
			}
			if kind == "dangling" {
				if _, err := os.Lstat(filepath.Join(root, "missing.yaml")); !os.IsNotExist(err) {
					t.Errorf("dangling target was created: %v", err)
				}
			}
			assertNoRepairTemps(t, root)
		})
	}
}

func makeRepairSymlink(t *testing.T, destination, link string) {
	t.Helper()
	if err := os.Symlink(destination, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
}

func assertRepairSymlinks(t *testing.T, links map[string]string) {
	t.Helper()
	for link, destination := range links {
		info, err := os.Lstat(link)
		if err != nil {
			t.Errorf("stat symlink %s: %v", link, err)
			continue
		}
		if info.Mode()&os.ModeSymlink == 0 {
			t.Errorf("symlink %s was replaced with a regular file", link)
			continue
		}
		if got, err := os.Readlink(link); err != nil || got != destination {
			t.Errorf("symlink %s destination = %q, %v; want %q", link, got, err, destination)
		}
	}
}

func assertNoRepairTemps(t *testing.T, dirs ...string) {
	t.Helper()
	for _, dir := range dirs {
		matches, err := filepath.Glob(filepath.Join(dir, ".riti-fix-*.tmp"))
		if err != nil || len(matches) != 0 {
			t.Errorf("repair temporary files in %s: %v, %v", dir, matches, err)
		}
	}
}
