// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package helm

import (
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"gopkg.in/yaml.v3"
)

// renderBackstagePortalConfig renders the Backstage ci-config ConfigMap and the
// backstage container's env, for the openriti-token provider checks.
func renderBackstagePortalConfig(t *testing.T, extraArgs ...string) (map[string]any, map[string]string) {
	t.Helper()

	args := append([]string{
		"--show-only", "templates/backstage/configmap-ci.yaml",
		"--show-only", "templates/backstage/deployment.yaml",
	}, backstageGuardOverrides...)
	rendered := renderControlPlane(t, append(args, extraArgs...)...)

	var appConfig map[string]any
	env := map[string]string{}
	dec := yaml.NewDecoder(strings.NewReader(rendered))
	for {
		var doc struct {
			Kind string            `yaml:"kind"`
			Data map[string]string `yaml:"data"`
			Spec struct {
				Template struct {
					Spec struct {
						Containers []struct {
							Name string `yaml:"name"`
							Env  []struct {
								Name  string `yaml:"name"`
								Value string `yaml:"value"`
							} `yaml:"env"`
						} `yaml:"containers"`
					} `yaml:"spec"`
				} `yaml:"template"`
			} `yaml:"spec"`
		}
		if err := dec.Decode(&doc); err != nil {
			break
		}
		switch doc.Kind {
		case "ConfigMap":
			if err := yaml.Unmarshal([]byte(doc.Data["app-config.ci.yaml"]), &appConfig); err != nil {
				t.Fatalf("failed to parse app-config.ci.yaml: %v", err)
			}
		case "Deployment":
			for _, c := range doc.Spec.Template.Spec.Containers {
				if c.Name != "backstage" {
					continue
				}
				for _, e := range c.Env {
					env[e.Name] = e.Value
				}
			}
		}
	}
	if appConfig == nil {
		t.Fatalf("the render has no app-config.ci.yaml:\n%s", rendered)
	}
	return appConfig, env
}

// authProviders returns auth.providers from a parsed app-config, or nil.
func authProviders(appConfig map[string]any) map[string]any {
	auth, _ := appConfig["auth"].(map[string]any)
	providers, _ := auth["providers"].(map[string]any)
	return providers
}

// mcpIdPLoginOn turns the login on with a real userinfo endpoint.
var mcpIdPLoginOn = []string{
	"--set", "backstage.auth.mcpIdpLogin.enabled=true",
	"--set", "security.oidc.userinfoUrl=https://idp.example.com/oauth2/userinfo",
}

// TestBackstage_MCPIdPLoginOn pins that turning the login on configures the
// openriti-token provider from security.oidc, so MCP clients can call the
// portal MCP actions with the IdP token.
func TestBackstage_MCPIdPLoginOn(t *testing.T) {
	appConfig, env := renderBackstagePortalConfig(t, append([]string{
		"--set", "security.oidc.jwksUrl=https://idp.example.com/oauth2/jwks",
	}, mcpIdPLoginOn...)...)

	want := map[string]any{
		"issuer":      "${OPENRITI_TOKEN_ISSUER}",
		"jwksUrl":     "${OPENRITI_TOKEN_JWKS_URL}",
		"userinfoUrl": "${OPENRITI_TOKEN_USERINFO_URL}",
	}
	if diff := cmp.Diff(want, authProviders(appConfig)["openriti-token"]); diff != "" {
		t.Errorf("openriti-token provider mismatch (-want +got):\n%s", diff)
	}

	wantEnv := map[string]string{
		"OPENRITI_TOKEN_ISSUER":       "https://idp.example.com",
		"OPENRITI_TOKEN_JWKS_URL":     "https://idp.example.com/oauth2/jwks",
		"OPENRITI_TOKEN_USERINFO_URL": "https://idp.example.com/oauth2/userinfo",
	}
	for name, value := range wantEnv {
		if env[name] != value {
			t.Errorf("env %s = %q, want %q", name, env[name], value)
		}
	}
}

// TestBackstage_MCPIdPLoginOff pins that the provider and its env vars are left
// out by default, so an upgrade needs no new values, and when security is off.
func TestBackstage_MCPIdPLoginOff(t *testing.T) {
	cases := map[string][]string{
		"default":      nil,
		"security off": {"--set", "backstage.auth.mcpIdpLogin.enabled=true", "--set", "security.enabled=false"},
	}
	for name, args := range cases {
		t.Run(name, func(t *testing.T) {
			appConfig, env := renderBackstagePortalConfig(t, args...)
			if _, ok := authProviders(appConfig)["openriti-token"]; ok {
				t.Errorf("openriti-token provider rendered: %v", appConfig["auth"])
			}
			for _, n := range []string{"OPENRITI_TOKEN_ISSUER", "OPENRITI_TOKEN_JWKS_URL", "OPENRITI_TOKEN_USERINFO_URL"} {
				if _, ok := env[n]; ok {
					t.Errorf("env %s rendered", n)
				}
			}
		})
	}
}

// TestBackstage_MCPIdPLoginWithGitHubOAuth pins that the provider and the
// GitHub OAuth provider share one auth.providers map, and that audiences are
// passed through.
func TestBackstage_MCPIdPLoginWithGitHubOAuth(t *testing.T) {
	appConfig, _ := renderBackstagePortalConfig(t, append([]string{
		"--set", "backstage.externalCI.githubActions.oauth.clientId=github-client",
		"--set", "backstage.auth.mcpIdpLogin.audiences={portal-mcp}",
	}, mcpIdPLoginOn...)...)

	providers := authProviders(appConfig)
	if _, ok := providers["github"]; !ok {
		t.Errorf("github provider missing: %v", providers)
	}
	token, _ := providers["openriti-token"].(map[string]any)
	if diff := cmp.Diff([]any{"portal-mcp"}, token["audiences"]); diff != "" {
		t.Errorf("audiences mismatch (-want +got):\n%s", diff)
	}
}

// TestBackstage_MCPIdPLoginPlaceholderUserinfo pins that turning the login on
// without a real userinfo endpoint fails the render, unless the portal is off.
func TestBackstage_MCPIdPLoginPlaceholderUserinfo(t *testing.T) {
	args := append([]string{"--set", "backstage.auth.mcpIdpLogin.enabled=true"}, backstageGuardOverrides...)

	_, err := tryRenderControlPlane(t, args...)
	if err == nil {
		t.Fatal("expected the render to fail on the placeholder userinfoUrl")
	}
	if !strings.Contains(err.Error(), "security.oidc.userinfoUrl contains placeholder domain") {
		t.Errorf("unexpected error: %v", err)
	}

	if _, err := tryRenderControlPlane(t, append(args, "--set", "backstage.enabled=false")...); err != nil {
		t.Errorf("the check must not apply when the portal is off: %v", err)
	}
}
