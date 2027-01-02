// Copyright 2027 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package lint_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/openriti-platform/openriti/internal/riti/cmd/config"
	"github.com/openriti-platform/openriti/internal/riti/cmd/lint"
	"github.com/openriti-platform/openriti/internal/riti/testutil"
	"github.com/openriti-platform/openriti/internal/version"
	"github.com/openriti-platform/openriti/tools/language-server/lint/templateconfig"
	"github.com/openriti-platform/openriti/tools/language-server/templates"
)

func TestLinterCommand(t *testing.T) {
	testutil.SetupTestHome(t)
	testutil.SetTransport(t, testutil.RoundTripFunc(func(_ *http.Request) (*http.Response, error) {
		t.Fatal("linter inventory must not contact a server")
		return nil, fmt.Errorf("unexpected request")
	}))

	cmd := lint.NewLinterCmd()
	require.Contains(t, cmd.Annotations, config.SkipContextBootstrapAnnotation)
	var output bytes.Buffer
	cmd.SetOut(&output)
	cmd.SetArgs([]string{"--version"})
	require.NoError(t, cmd.Execute())
	var got templates.Inventory
	require.NoError(t, json.Unmarshal(output.Bytes(), &got))
	want, err := templates.CurrentEmbeddedInventory(version.Get().Version)
	require.NoError(t, err)
	require.Equal(t, want, got)
}

func TestInventoryWithoutConfiguration(t *testing.T) {
	current, err := templates.CurrentEmbeddedInventory("not-set")
	require.NoError(t, err)
	legacy, err := templates.EmbeddedInventory("not-set")
	require.NoError(t, err)
	for _, command := range []struct {
		name string
		args []string
		want templates.Inventory
	}{
		{"linter", []string{"linter", "--version"}, current},
		{"legacy", []string{"version", "--templates"}, legacy},
		{"legacy explicit true", []string{"version", "--templates=true"}, legacy},
	} {
		t.Run(command.name, func(t *testing.T) {
			testInventoryWithoutConfiguration(t, command.args, command.want)
		})
	}
}

func testInventoryWithoutConfiguration(t *testing.T, args []string, want templates.Inventory) {
	t.Helper()
	for _, scenario := range []string{"absent", "malformed", "unwritable home"} {
		t.Run(scenario, func(t *testing.T) {
			home, workspace := t.TempDir(), t.TempDir()
			t.Setenv("HOME", home)
			t.Setenv("USERPROFILE", home)
			// Inventory must also ignore the linter's on-disk version selection and
			// working-directory manifest, even when both are malformed.
			toolkitConfig := filepath.Join(workspace, "config.json")
			writeFixture(t, workspace, "config.json", "invalid JSON")
			writeFixture(t, workspace, "template-version.json", "invalid JSON")
			t.Setenv(templateconfig.EnvConfigPath, toolkitConfig)
			if scenario == "malformed" {
				require.NoError(t, os.Mkdir(filepath.Join(home, ".openriti"), 0o700))
				require.NoError(t, os.WriteFile(filepath.Join(home, ".openriti", "config"), []byte("contexts: ["), 0o600))
			}
			if scenario == "unwritable home" {
				if runtime.GOOS == "windows" {
					t.Skip("Unix directory permissions do not make a Windows home unwritable")
				}
				require.NoError(t, os.Chmod(home, 0o500))
				t.Cleanup(func() { _ = os.Chmod(home, 0o700) })
				probe := filepath.Join(home, "write-probe")
				if err := os.WriteFile(probe, nil, 0o600); err == nil {
					require.NoError(t, os.Remove(probe))
					t.Skip("current privileges can write to a read-only directory")
				}
			}
			before := homeFiles(t, home)
			code, stdout, stderr := runCLIAt(t, workspace, home, args...)
			require.Equal(t, 0, code, "stdout: %s\nstderr: %s", stdout, stderr)
			require.Empty(t, stderr)
			var got templates.Inventory
			require.NoError(t, json.Unmarshal([]byte(stdout), &got))
			require.Equal(t, want, got)
			require.Equal(t, before, homeFiles(t, home), "inventory must not change configuration")
			data, err := os.ReadFile(toolkitConfig)
			require.NoError(t, err)
			require.Equal(t, "invalid JSON", string(data))

			helpArgs := []string{"linter"}
			if args[0] != "linter" {
				helpArgs = []string{"version", "--help"}
			}
			code, stdout, stderr = runCLIAt(t, workspace, home, helpArgs...)
			require.Zero(t, code, "stderr: %s", stderr)
			require.Contains(t, stdout, "Usage:")
			if args[0] == "linter" {
				require.Contains(t, stdout, "--version")
			}
			require.Empty(t, stderr)
			require.Equal(t, before, homeFiles(t, home))
		})
	}
}

func homeFiles(t *testing.T, home string) map[string]string {
	t.Helper()
	result := make(map[string]string)
	files := os.DirFS(home)
	require.NoError(t, fs.WalkDir(files, ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			result[path] = "directory"
			return nil
		}
		data, err := fs.ReadFile(files, path)
		result[path] = string(data)
		return err
	}))
	return result
}

func TestLinterDoesNotChangeOtherContextInitialization(t *testing.T) {
	for _, args := range [][]string{{"version"}, {"version", "--templates=false"}} {
		t.Run(fmt.Sprint(args), func(t *testing.T) {
			t.Run("ordinary version still creates initial context", func(t *testing.T) {
				home := t.TempDir()
				t.Setenv("OPENRITI_API_ENDPOINT", "http://127.0.0.1:1")
				code, stdout, stderr := runCLIAt(t, t.TempDir(), home, args...)
				require.Zero(t, code, "stderr: %s", stderr)
				require.Contains(t, stdout, "Client:")
				require.Contains(t, stdout, "Server: <not connected>")
				require.FileExists(t, filepath.Join(home, ".openriti", "config"))
			})
			t.Run("ordinary version still rejects malformed context", func(t *testing.T) {
				home := t.TempDir()
				require.NoError(t, os.Mkdir(filepath.Join(home, ".openriti"), 0o700))
				require.NoError(t, os.WriteFile(filepath.Join(home, ".openriti", "config"), []byte("contexts: ["), 0o600))
				before := homeFiles(t, home)
				code, stdout, stderr := runCLIAt(t, t.TempDir(), home, args...)
				require.Equal(t, 1, code)
				require.Empty(t, stdout)
				require.Contains(t, stderr, "failed to parse config")
				require.Equal(t, before, homeFiles(t, home))
			})
		})
	}
}
