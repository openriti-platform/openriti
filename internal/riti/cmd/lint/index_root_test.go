// Copyright 2027 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package lint

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestFindRepoRootFallback(t *testing.T) {
	// Register restoration before unsetting: Git treats empty values as overrides.
	for _, name := range []string{"GIT_DIR", "GIT_WORK_TREE"} {
		t.Setenv(name, "")
		if err := os.Unsetenv(name); err != nil {
			t.Fatal(err)
		}
	}
	for _, mode := range []string{"outside Git", "Git unavailable"} {
		t.Run(mode, func(t *testing.T) {
			root := t.TempDir()
			dir := filepath.Join(root, "project")
			if err := os.Mkdir(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			t.Chdir(root)
			t.Setenv("GIT_CEILING_DIRECTORIES", root)
			if mode == "Git unavailable" {
				t.Setenv("PATH", "")
			}
			for _, input := range []string{"project", dir} {
				want, err := filepath.Abs(input)
				if err != nil {
					t.Fatal(err)
				}
				if got := findRepoRoot(input); got != want {
					t.Errorf("findRepoRoot(%q) = %q, want containing directory %q", input, got, want)
				}
			}
		})
	}
}

func TestFindRepoRootPreservesRepositoryScope(t *testing.T) {
	for _, name := range []string{"GIT_DIR", "GIT_WORK_TREE"} {
		t.Setenv(name, "")
		if err := os.Unsetenv(name); err != nil {
			t.Fatal(err)
		}
	}
	root := t.TempDir()
	if output, err := exec.Command("git", "init", "-q", root).CombinedOutput(); err != nil {
		t.Fatalf("initialize repository: %v\n%s", err, output)
	}
	dir := filepath.Join(root, "apps", "service")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Chdir(root)
	want, err := os.Stat(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, input := range []string{filepath.Join("apps", "service"), dir} {
		resolved := findRepoRoot(input)
		got, err := os.Stat(resolved)
		if err != nil {
			t.Fatal(err)
		}
		if !filepath.IsAbs(resolved) || !os.SameFile(got, want) {
			t.Errorf("findRepoRoot(%q) = %q, want repository root %q", input, resolved, root)
		}
	}
}
