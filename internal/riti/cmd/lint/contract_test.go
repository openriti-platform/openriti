// Copyright 2025 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package lint_test

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/openriti-platform/openriti/internal/riti/cmd/config"
	"github.com/openriti-platform/openriti/internal/riti/testutil"
	"github.com/openriti-platform/openriti/tools/language-server/lint/templateconfig"
)

// modulePath is the fork's riti entry point. The linter has no binary of its own;
// it is reached as `riti lint`, so the contract is exercised through this one.
const modulePath = "github.com/openriti-platform/openriti/cmd/riti"

var binPath string

// TestMain builds the riti binary once, so the tests exercise the real
// process: entry point, flag parsing, exit codes, and the stdout/stderr split.
// Building here rather than expecting a prebuilt binary keeps the test
// self-contained; the linter's per-process state (color, selected template
// version) also cannot leak between scenarios this way.
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "riti-lint-test-")
	if err != nil {
		panic(err)
	}
	binPath = filepath.Join(dir, "riti")
	if runtime.GOOS == "windows" {
		binPath += ".exe"
	}

	build := exec.Command("go", "build", "-o", binPath, modulePath)
	build.Stderr = os.Stderr
	if err := build.Run(); err != nil {
		os.RemoveAll(dir)
		panic(fmt.Sprintf("building riti binary: %v", err))
	}

	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

// runCLI runs the built riti binary and returns exit code, stdout and stderr.
func runCLI(t *testing.T, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	return runCLIAt(t, "", authenticatedHome(t), args...)
}

func runCLIAt(t *testing.T, dir, home string, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	cmd := exec.Command(binPath, args...)
	cmd.Dir = dir
	// Use plain markers regardless of the invoking environment.
	cmd.Env = append(os.Environ(), "NO_COLOR=1", "HOME="+home, "USERPROFILE="+home)
	var out, errBuf bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errBuf
	err := cmd.Run()
	if err != nil {
		var ee *exec.ExitError
		if !errors.As(err, &ee) {
			t.Fatalf("running %s %v: %v", binPath, args, err)
		}
		code = ee.ExitCode()
	}
	return code, out.String(), errBuf.String()
}

func writeFixture(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
		t.Fatalf("write %s: %v", name, err)
	}
}

func authenticatedHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	token, err := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{"exp": time.Now().Add(time.Hour).Unix()}).SignedString([]byte("test-only"))
	if err != nil {
		t.Fatal(err)
	}
	testutil.WriteRitiConfig(t, home, &config.StoredConfig{
		CurrentContext: "test", ControlPlanes: []config.ControlPlane{{Name: "test", URL: "http://127.0.0.1:1"}}, Credentials: []config.Credential{{Name: "test", Token: token}},
		Contexts: []config.Context{{Name: "test", ControlPlane: "test", Credentials: "test"}},
	})
	return home
}

func TestRemovedDryRunDoesNotWrite(t *testing.T) {
	home := authenticatedHome(t)
	t.Setenv(templateconfig.EnvConfigPath, filepath.Join(t.TempDir(), "config.json"))

	for _, flag := range []string{"-dry-run", "--dry-run"} {
		for _, target := range []string{".", "./typo.yaml"} {
			t.Run(flag+"/"+target, func(t *testing.T) {
				dir := t.TempDir()
				writeFixture(t, dir, "typo.yaml", typoComponent)

				code, stdout, stderr := runCLIAt(t, dir, home, "lint", "--fix", target, flag)
				if code != 2 {
					t.Fatalf("exit %d, want 2\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
				}
				data, err := os.ReadFile(filepath.Join(dir, "typo.yaml"))
				if err != nil {
					t.Fatal(err)
				}
				if string(data) != typoComponent {
					t.Fatal("rejected dry-run invocation modified the source file")
				}
			})
		}
	}
}
