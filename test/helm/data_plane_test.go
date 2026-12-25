// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package helm

import (
	"os/exec"
	"strings"
	"testing"
)

// TestDataPlaneChart_GatewayValidation checks that the hostname and listener
// port guards apply only to listeners the chart renders. An agent-only install
// turns the gateway off and has no hostname to set (#5974).
func TestDataPlaneChart_GatewayValidation(t *testing.T) {
	helm, err := exec.LookPath("helm")
	if err != nil {
		t.Skip("helm is not installed; skipping the data plane gateway checks")
	}

	const (
		tlsError         = "gateway.tls.hostname contains placeholder domain"
		passthroughError = "gateway.tlsPassthrough.hostname contains placeholder domain"
		portError        = "must be unique across all enabled listeners"
	)
	passthrough := []string{
		"gateway.tlsPassthrough.enabled=true",
		"gateway.tlsPassthrough.hostname=*.openritiapis.invalid",
	}

	tests := []struct {
		name    string
		values  []string
		wantErr string
	}{
		{name: "default values", wantErr: tlsError},
		{name: "real hostname", values: []string{"gateway.tls.hostname=example.com"}},
		{name: "TLS off", values: []string{"gateway.tls.enabled=false"}},
		{name: "gateway off", values: []string{"gateway.enabled=false"}},
		{
			name:    "passthrough placeholder",
			values:  append([]string{"gateway.tls.hostname=example.com"}, passthrough...),
			wantErr: passthroughError,
		},
		{
			name:   "passthrough placeholder with the gateway off",
			values: append([]string{"gateway.enabled=false"}, passthrough...),
		},
		{
			name:    "duplicate listener ports",
			values:  []string{"gateway.tls.hostname=example.com", "gateway.httpPort=8443", "gateway.httpsPort=8443"},
			wantErr: portError,
		},
		{
			name:   "duplicate listener ports with the gateway off",
			values: []string{"gateway.enabled=false", "gateway.httpPort=8443", "gateway.httpsPort=8443"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			args := []string{"template", "openriti", dataPlaneChart, "--namespace", "openriti-data-plane"}
			for _, v := range tt.values {
				args = append(args, "--set", v)
			}

			out, err := exec.CommandContext(t.Context(), helm, args...).CombinedOutput()
			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("the chart must render: %v\n%s", err, out)
				}
				return
			}
			if err == nil {
				t.Fatalf("the chart must not render, want an error containing %q", tt.wantErr)
			}
			if !strings.Contains(string(out), tt.wantErr) {
				t.Errorf("got error %q, want it to contain %q", out, tt.wantErr)
			}
		})
	}
}
