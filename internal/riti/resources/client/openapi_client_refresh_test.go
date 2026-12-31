// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package client

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/openriti-platform/openriti/internal/riti/cmd/config"
	"github.com/openriti-platform/openriti/internal/riti/testutil"
)

func signedJWT(t *testing.T, subject string, expiry time.Time) string {
	t.Helper()
	token, err := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{
		"sub": subject,
		"exp": expiry.Unix(),
	}).SignedString([]byte("test-secret"))
	require.NoError(t, err)
	return token
}

// A context switch in another riti process must not make a running command send the newly
// selected context's token to the control plane it started with.
func TestNewClient_RefreshKeepsStartingContext(t *testing.T) {
	testutil.SetupTestHome(t)

	refreshed := signedJWT(t, "first-refreshed", time.Now().Add(time.Hour))
	var gotAuth string
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		var body string
		switch r.URL.Path {
		case "/.well-known/oauth-protected-resource":
			body = `{"authorization_servers":["` + srv.URL + `"],"openriti_clients":[{"name":"cli","client_id":"cli-id"}]}`
		case "/.well-known/openid-configuration":
			body = `{"authorization_endpoint":"` + srv.URL + `/authorize","token_endpoint":"` + srv.URL + `/token"}`
		case "/token":
			body = `{"access_token":"` + refreshed + `","token_type":"Bearer","expires_in":3600}`
		default:
			gotAuth = r.Header.Get("Authorization")
			body = `{}`
		}
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()

	cfg := &config.StoredConfig{
		CurrentContext: "first",
		ControlPlanes: []config.ControlPlane{
			{Name: "first-cp", URL: srv.URL},
			{Name: "second-cp", URL: "http://second.invalid"},
		},
		Credentials: []config.Credential{
			{
				Name:         "first-cred",
				ClientID:     "cli-id",
				Token:        signedJWT(t, "first", time.Now().Add(-time.Minute)),
				RefreshToken: "first-refresh-token",
				AuthMethod:   "authorization_code",
			},
			{Name: "second-cred", Token: signedJWT(t, "second", time.Now().Add(time.Hour))},
		},
		Contexts: []config.Context{
			{Name: "first", ControlPlane: "first-cp", Credentials: "first-cred"},
			{Name: "second", ControlPlane: "second-cp", Credentials: "second-cred"},
		},
	}
	require.NoError(t, config.SaveStoredConfig(cfg))

	c, err := NewClient()
	require.NoError(t, err)

	cfg.CurrentContext = "second"
	require.NoError(t, config.SaveStoredConfig(cfg))

	_, err = c.GetMetadata(context.Background())
	require.NoError(t, err)
	assert.Equal(t, "Bearer "+refreshed, gotAuth)

	stored, err := config.LoadStoredConfig()
	require.NoError(t, err)
	assert.Equal(t, "second", stored.CurrentContext)
}
