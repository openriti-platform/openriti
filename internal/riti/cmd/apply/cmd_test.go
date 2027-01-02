// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package apply

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/openriti-platform/openriti/internal/riti/cmd/config"
	lintcmd "github.com/openriti-platform/openriti/internal/riti/cmd/lint"
	"github.com/openriti-platform/openriti/internal/riti/resources/client"
	"github.com/openriti-platform/openriti/internal/riti/testutil"
)

// newClientFactory wraps client.NewClient into a NewClientFunc.
func newClientFactory() client.NewClientFunc {
	return func() (client.Interface, error) {
		return client.NewClient()
	}
}

// --- NewApplyCmd structure ---

func TestNewApplyCmd_Structure(t *testing.T) {
	f := func() (client.Interface, error) { return nil, fmt.Errorf("unused") }
	cmd := NewApplyCmd(f)

	assert.Equal(t, "apply", cmd.Use)
	assert.NotEmpty(t, cmd.Short)
	assert.NotEmpty(t, cmd.Long)
	assert.NotNil(t, cmd.RunE)
	assert.NotNil(t, cmd.PreRunE)
}

func TestNewApplyCmd_FileFlag(t *testing.T) {
	f := func() (client.Interface, error) { return nil, fmt.Errorf("unused") }
	cmd := NewApplyCmd(f)

	flag := cmd.Flags().Lookup("file")
	require.NotNil(t, flag, "expected --file flag")
	assert.Equal(t, "f", flag.Shorthand)
	assert.Equal(t, "", flag.DefValue)
}

func TestNewApplyCmd_DryRunFlag(t *testing.T) {
	f := func() (client.Interface, error) { return nil, fmt.Errorf("unused") }
	cmd := NewApplyCmd(f)

	flag := cmd.Flags().Lookup("dry-run")
	require.NotNil(t, flag, "expected --dry-run flag")
	assert.Equal(t, "false", flag.DefValue)
}

// --- RunE: factory error ---

func TestNewApplyCmd_FactoryError(t *testing.T) {
	f := func() (client.Interface, error) { return nil, fmt.Errorf("factory failed") }
	cmd := NewApplyCmd(f)

	err := cmd.RunE(cmd, nil)
	require.Error(t, err)
	assert.EqualError(t, err, "factory failed")
}

// --- RunE: missing file flag ---

func TestNewApplyCmd_RunE_NoFile(t *testing.T) {
	home := testutil.SetupTestHome(t)
	writeTestRitiConfig(t, home)

	testutil.SetTransport(t, testutil.RoundTripFunc(func(_ *http.Request) (*http.Response, error) {
		t.Fatal("no HTTP call expected")
		return nil, nil
	}))

	cmd := NewApplyCmd(newClientFactory())
	err := cmd.RunE(cmd, nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "file path is required")
}

// --- RunE: happy path (create namespace) ---

func TestNewApplyCmd_RunE_CreateNamespace(t *testing.T) {
	home := testutil.SetupTestHome(t)
	writeTestRitiConfig(t, home)

	testutil.SetTransport(t, testutil.RoundTripFunc(func(r *http.Request) (*http.Response, error) {
		switch {
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/namespaces/cmd-ns"):
			return &http.Response{
				StatusCode: http.StatusNotFound,
				Body:       io.NopCloser(bytes.NewReader([]byte(`{"error":"not found"}`))),
				Header:     http.Header{},
			}, nil
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/namespaces"):
			return testutil.JSONResp(http.StatusCreated, map[string]any{
				keyMetadata: map[string]any{keyName: "cmd-ns"},
			}), nil
		default:
			return &http.Response{
				StatusCode: http.StatusNotFound,
				Body:       http.NoBody,
				Header:     http.Header{},
			}, nil
		}
	}))

	dir := t.TempDir()
	yamlFile := filepath.Join(dir, "ns.yaml")
	require.NoError(t, os.WriteFile(yamlFile, []byte(`kind: Namespace
apiVersion: core.openriti.dev/v1alpha1
metadata:
  name: cmd-ns
`), 0600))

	cmd := NewApplyCmd(newClientFactory())
	require.NoError(t, cmd.Flags().Set("file", yamlFile))

	out := testutil.CaptureStdout(t, func() {
		err := cmd.RunE(cmd, nil)
		require.NoError(t, err)
	})
	assert.Contains(t, out, "namespace/cmd-ns created")
}

// --- RunE: happy path (update existing namespace) ---

func TestNewApplyCmd_RunE_UpdateNamespace(t *testing.T) {
	home := testutil.SetupTestHome(t)
	writeTestRitiConfig(t, home)

	testutil.SetTransport(t, testutil.RoundTripFunc(func(r *http.Request) (*http.Response, error) {
		switch {
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/namespaces/upd-ns"):
			return testutil.JSONResp(http.StatusOK, map[string]any{
				keyMetadata: map[string]any{keyName: "upd-ns"},
			}), nil
		case r.Method == http.MethodPut && strings.HasSuffix(r.URL.Path, "/namespaces/upd-ns"):
			return testutil.JSONResp(http.StatusOK, map[string]any{
				keyMetadata: map[string]any{keyName: "upd-ns"},
			}), nil
		default:
			return &http.Response{
				StatusCode: http.StatusNotFound,
				Body:       http.NoBody,
				Header:     http.Header{},
			}, nil
		}
	}))

	dir := t.TempDir()
	yamlFile := filepath.Join(dir, "ns.yaml")
	require.NoError(t, os.WriteFile(yamlFile, []byte(`kind: Namespace
metadata:
  name: upd-ns
`), 0600))

	cmd := NewApplyCmd(newClientFactory())
	require.NoError(t, cmd.Flags().Set("file", yamlFile))

	out := testutil.CaptureStdout(t, func() {
		err := cmd.RunE(cmd, nil)
		require.NoError(t, err)
	})
	assert.Contains(t, out, "namespace/upd-ns configured")
}

const applyComponent = `apiVersion: openriti.dev/v1alpha1
kind: Component
metadata:
  name: cmd-component
  namespace: default
spec:
  componentType:
    kind: ClusterComponentType
    name: deployment/service
  owner:
    projectName: default
`

func TestNewApplyCmd_InvalidPreflightBlocksRequests(t *testing.T) {
	testutil.SetupTestHome(t)
	testutil.SetTransport(t, testutil.RoundTripFunc(func(req *http.Request) (*http.Response, error) {
		t.Fatalf("failed preflight attempted an HTTP request: %s", req.URL.Path)
		return nil, nil
	}))

	for _, tc := range []struct {
		name    string
		content string
		want    string
	}{
		{"schema finding", strings.Replace(applyComponent, "cmd-component", "INVALID", 1), "4:3 [name-invalid]"},
		{"parse failure", "apiVersion: openchoreo.dev/v1alpha1\nkind: Component\nspec: [\n", "[yaml-parse-error]"},
		{"missing file", "", "[file-read-error]"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			require.NoError(t, exec.Command("git", "init", "-q", dir).Run())
			path := filepath.Join(dir, "component.yaml")
			if tc.content != "" {
				require.NoError(t, os.WriteFile(path, []byte(tc.content), 0o600))
			}
			cmd := NewApplyCmd(func() (client.Interface, error) {
				t.Fatal("failed preflight reached the client factory")
				return nil, nil
			})
			var out, stderr bytes.Buffer
			cmd.SetOut(&out)
			cmd.SetErr(&stderr)
			cmd.SilenceErrors, cmd.SilenceUsage = true, true
			cmd.SetArgs([]string{"-f", path})

			status, deliberate := lintcmd.ExitStatus(cmd.Execute())
			require.True(t, deliberate)
			assert.Equal(t, 1, status)
			assert.Contains(t, out.String(), "YAML VALIDATION\n  ERROR "+path)
			assert.Contains(t, out.String(), tc.want)
			assert.Contains(t, out.String(), "Validation failed")
			assert.NotContains(t, out.String()+stderr.String(), `"linter_version"`)
		})
	}
}

func TestNewApplyCmd_ReleaseLinesSamplePassesPreflight(t *testing.T) {
	testutil.SetupTestHome(t)
	testutil.SetTransport(t, testutil.RoundTripFunc(func(req *http.Request) (*http.Response, error) {
		t.Fatalf("unauthenticated preflight attempted an HTTP request: %s", req.URL.Path)
		return nil, nil
	}))

	sample, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "samples", "release-lines", "release-lines.yaml"))
	require.NoError(t, err)
	dir := t.TempDir()
	require.NoError(t, exec.Command("git", "init", "-q", dir).Run())
	path := filepath.Join(dir, "release-lines.yaml")
	require.NoError(t, os.WriteFile(path, sample, 0o600))

	cmd := NewApplyCmd(func() (client.Interface, error) {
		t.Fatal("unauthenticated apply reached the client factory")
		return nil, nil
	})
	var out, stderr bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&stderr)
	cmd.SilenceErrors, cmd.SilenceUsage = true, true
	cmd.SetArgs([]string{"-f", path})

	// Valid YAML passes the preflight and reaches the existing login check.
	require.ErrorContains(t, cmd.Execute(), "Authentication required")
	assert.Contains(t, out.String(), "Validation passed")
	assert.NotContains(t, out.String()+stderr.String(), "missing-ref-kind")
	assert.NotContains(t, out.String()+stderr.String(), "missing-ref-name")
}

func TestNewApplyCmd_ApplyAfterPreflightOrSkip(t *testing.T) {
	home := testutil.SetupTestHome(t)
	testutil.WriteRitiConfig(t, home, config.StoredConfig{
		CurrentContext: "test",
		ControlPlanes:  []config.ControlPlane{{Name: "cp", URL: "http://mock-api"}},
		Credentials:    []config.Credential{{Name: "cred", Token: testutil.NonExpiredJWT}},
		Contexts:       []config.Context{{Name: "test", ControlPlane: "cp", Credentials: "cred"}},
	})
	var applied bool
	testutil.SetTransport(t, testutil.RoundTripFunc(func(req *http.Request) (*http.Response, error) {
		if req.Method == http.MethodPost && strings.HasSuffix(req.URL.Path, "/namespaces/default/components") {
			applied = true
			return testutil.JSONResp(http.StatusCreated, map[string]any{"metadata": map[string]string{"name": "cmd-component"}}), nil
		}
		return testutil.JSONResp(http.StatusNotFound, map[string]string{"error": "not found"}), nil
	}))

	for _, tc := range []struct {
		name       string
		content    string
		flags      []string
		wantReport bool
	}{
		{"valid preflight", applyComponent, nil, true},
		{"skip lint for a fixable typo", strings.Replace(applyComponent, "componentType:", "componentTyp:", 1), []string{"--ignore-lint"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			applied = false
			dir := t.TempDir()
			require.NoError(t, exec.Command("git", "init", "-q", dir).Run())
			path := filepath.Join(dir, "component.yaml")
			require.NoError(t, os.WriteFile(path, []byte(tc.content), 0o600))
			cmd := NewApplyCmd(newClientFactory())
			var preflight bytes.Buffer
			cmd.SetOut(&preflight)
			cmd.SetArgs(append([]string{"-f", path}, tc.flags...))
			out := testutil.CaptureStdout(t, func() { require.NoError(t, cmd.Execute()) })
			assert.True(t, applied)
			if tc.wantReport {
				assert.Contains(t, preflight.String(), "Validation passed")
			} else {
				assert.Empty(t, preflight.String())
			}
			assert.Contains(t, out, "component/cmd-component created")
			assert.NotContains(t, preflight.String()+out, `"linter_version"`)
		})
	}
}

func TestNewApplyCmd_IgnoreLintStillRequiresLogin(t *testing.T) {
	testutil.SetupTestHome(t)
	path := filepath.Join(t.TempDir(), "component.yaml")
	require.NoError(t, os.WriteFile(path, []byte(applyComponent), 0o600))
	cmd := NewApplyCmd(func() (client.Interface, error) {
		t.Fatal("unauthenticated apply reached the client factory")
		return nil, nil
	})
	var preflight bytes.Buffer
	cmd.SetOut(&preflight)
	cmd.SilenceErrors, cmd.SilenceUsage = true, true
	cmd.SetArgs([]string{"-f", path, "--ignore-lint"})

	require.ErrorContains(t, cmd.Execute(), "Authentication required")
	assert.Empty(t, preflight.String())
}

func TestNewApplyCmd_RunE_DryRun(t *testing.T) {
	home := testutil.SetupTestHome(t)
	writeTestRitiConfig(t, home)

	testutil.SetTransport(t, testutil.RoundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/namespaces/dry-ns") {
			return &http.Response{
				StatusCode: http.StatusNotFound,
				Body:       io.NopCloser(bytes.NewReader([]byte(`{"error":"not found"}`))),
				Header:     http.Header{},
			}, nil
		}
		if r.Method == http.MethodPost {
			t.Fatal("POST should not be called in dry-run")
		}
		return &http.Response{StatusCode: http.StatusNotFound, Body: http.NoBody}, nil
	}))

	dir := t.TempDir()
	yamlFile := filepath.Join(dir, "ns.yaml")
	require.NoError(t, os.WriteFile(yamlFile, []byte(`kind: Namespace
metadata:
  name: dry-ns
`), 0600))

	cmd := NewApplyCmd(newClientFactory())
	require.NoError(t, cmd.Flags().Set("file", yamlFile))
	require.NoError(t, cmd.Flags().Set("dry-run", "true"))

	out := testutil.CaptureStdout(t, func() {
		err := cmd.RunE(cmd, nil)
		require.NoError(t, err)
	})
	assert.Contains(t, out, "namespace/dry-ns created (dry run)")
	assert.Contains(t, out, "Dry run: 1 resource(s) would be applied from 1 file(s)")
}
