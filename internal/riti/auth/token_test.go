// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package auth

import (
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/openriti-platform/openriti/internal/riti/cmd/config"
)

// signTestJWT creates a JWT signed with HS256 using a test key.
func signTestJWT(t *testing.T, claims jwt.MapClaims) string {
	t.Helper()
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	s, err := token.SignedString([]byte("test-secret"))
	require.NoError(t, err, "failed to sign test JWT")
	return s
}

func TestIsTokenExpired(t *testing.T) {
	tests := []struct {
		name  string
		token string
		want  bool
	}{
		{
			name:  "empty token returns false",
			token: "",
			want:  false,
		},
		{
			name: "valid non-expired JWT",
			token: signTestJWT(t, jwt.MapClaims{
				"exp": time.Now().Add(10 * time.Minute).Unix(),
			}),
			want: false,
		},
		{
			name: "expired JWT",
			token: signTestJWT(t, jwt.MapClaims{
				"exp": time.Now().Add(-10 * time.Minute).Unix(),
			}),
			want: true,
		},
		{
			name: "expiring within 1 minute",
			token: signTestJWT(t, jwt.MapClaims{
				"exp": time.Now().Add(30 * time.Second).Unix(),
			}),
			want: true,
		},
		{
			name:  "malformed token",
			token: "not-a-jwt-at-all",
			want:  true,
		},
		{
			name: "no exp claim",
			token: signTestJWT(t, jwt.MapClaims{
				"sub": "user123",
			}),
			want: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := IsTokenExpired(tt.token)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestCanRefresh(t *testing.T) {
	tests := []struct {
		name string
		cred *config.Credential
		want bool
	}{
		{
			name: "nil credential",
			cred: nil,
			want: false,
		},
		{
			name: "authorization_code with refresh token",
			cred: &config.Credential{
				AuthMethod:   "authorization_code",
				RefreshToken: "refresh-token",
			},
			want: true,
		},
		{
			name: "authorization_code without refresh token",
			cred: &config.Credential{
				AuthMethod: "authorization_code",
			},
			want: false,
		},
		{
			name: "non-authorization_code method with refresh token and no client credentials",
			cred: &config.Credential{
				AuthMethod:   "pkce",
				RefreshToken: "refresh-token",
			},
			want: false,
		},
		{
			name: "client credentials present",
			cred: &config.Credential{
				ClientID:     "client-id",
				ClientSecret: "client-secret",
			},
			want: true,
		},
		{
			name: "only client ID present",
			cred: &config.Credential{
				ClientID: "client-id",
			},
			want: false,
		},
		{
			name: "only client secret present",
			cred: &config.Credential{
				ClientSecret: "client-secret",
			},
			want: false,
		},
		{
			name: "empty credential",
			cred: &config.Credential{},
			want: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := CanRefresh(tt.cred)
			assert.Equal(t, tt.want, got)
		})
	}
}
