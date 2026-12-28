// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package component

import (
	"bytes"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/openriti-platform/openriti/internal/riti/resources/client"
)

func TestBuildExecWebSocketURL(t *testing.T) {
	tests := []struct {
		name       string
		base       string
		params     ExecParams
		wantScheme string
		wantPath   string
		wantKeys   []string // query keys that must be present
	}{
		{
			name: "http converts to ws",
			base: "http://localhost:8080",
			params: ExecParams{
				Namespace: "default",
				Component: "my-service",
			},
			wantScheme: "ws://",
			wantPath:   "/exec/namespaces/default/components/my-service",
		},
		{
			name: "release line is passed through",
			base: "http://localhost:8080",
			params: ExecParams{
				Namespace:   "default",
				Component:   "hello",
				ReleaseLine: "next",
			},
			wantScheme: "ws://",
			wantPath:   "/exec/namespaces/default/components/hello",
			wantKeys:   []string{"releaseLine"},
		},
		{
			name: "https converts to wss",
			base: "https://api.example.com",
			params: ExecParams{
				Namespace: "ns",
				Component: "comp",
			},
			wantScheme: "wss://",
			wantPath:   "/exec/namespaces/ns/components/comp",
		},
		{
			name: "all flags set",
			base: "http://localhost:8080",
			params: ExecParams{
				Namespace:   "acme",
				Project:     "store",
				Component:   "api",
				Environment: "dev",
				Container:   "app",
				TTY:         true,
				Stdin:       true,
				Command:     []string{"echo", "hello world"},
			},
			wantScheme: "ws://",
			wantPath:   "/exec/namespaces/acme/components/api",
			wantKeys:   []string{"project", "env", "container", "tty", "stdin", "command"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := buildExecWebSocketURL(tt.base, tt.params)
			require.NoError(t, err)
			assert.True(t, strings.HasPrefix(got, tt.wantScheme),
				"expected scheme %q, got URL %q", tt.wantScheme, got)
			assert.Contains(t, got, tt.wantPath)
			for _, key := range tt.wantKeys {
				assert.Contains(t, got, key+"=")
			}
		})
	}
}

func TestNewExecCmdArgParsing(t *testing.T) {
	tests := []struct {
		name       string
		args       []string
		wantComp   string
		wantCmdLen int // expected length of command after --
	}{
		{
			name:       "component name only, no --",
			args:       []string{"my-service"},
			wantComp:   "my-service",
			wantCmdLen: 0,
		},
		{
			name:       "component with -- separator and single command",
			args:       []string{"my-service", "--", "ls"},
			wantComp:   "my-service",
			wantCmdLen: 1,
		},
		{
			name:       "component with -- separator and multi-word command",
			args:       []string{"my-service", "--", "echo", "hello", "world"},
			wantComp:   "my-service",
			wantCmdLen: 3,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var capturedComp string
			var capturedCmd []string

			cmd := newExecCmd(func() (client.Interface, error) { return nil, nil })
			cmd.PreRunE = nil
			cmd.RunE = func(cmd *cobra.Command, args []string) error {
				capturedComp = args[0]
				if dash := cmd.ArgsLenAtDash(); dash > 0 {
					capturedCmd = args[dash:]
				}
				return nil
			}
			cmd.SetArgs(tt.args)
			err := cmd.Execute()
			require.NoError(t, err)
			assert.Equal(t, tt.wantComp, capturedComp)
			assert.Equal(t, tt.wantCmdLen, len(capturedCmd))
		})
	}
}

func TestExecStreams(t *testing.T) {
	const warning = "Unable to use a TTY - input is not a terminal\n"

	tests := []struct {
		name            string
		args            []string
		stdinIsTerminal bool
		wantTTY         bool
		wantStdin       bool
		wantWarning     string
	}{
		{name: "default in a terminal", stdinIsTerminal: true, wantTTY: true, wantStdin: true},
		{name: "default without a terminal", wantStdin: true},
		{name: "-it in a terminal", args: []string{"-it"}, stdinIsTerminal: true, wantTTY: true, wantStdin: true},
		{name: "-it without a terminal", args: []string{"-it"}, wantStdin: true, wantWarning: warning},
		{name: "-t without a terminal", args: []string{"-t"}, wantWarning: warning},
		{name: "-i without a terminal", args: []string{"-i"}, wantStdin: true},
		{name: "-i in a terminal", args: []string{"-i"}, stdinIsTerminal: true, wantStdin: true},
		{name: "both off", args: []string{"--tty=false", "--stdin=false"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cmd := newExecCmd(func() (client.Interface, error) { return nil, nil })
			var stderr bytes.Buffer
			cmd.SetErr(&stderr)
			require.NoError(t, cmd.ParseFlags(tt.args))

			tty, stdin := execStreams(cmd, tt.stdinIsTerminal)

			assert.Equal(t, tt.wantTTY, tty)
			assert.Equal(t, tt.wantStdin, stdin)
			assert.Equal(t, tt.wantWarning, stderr.String())
		})
	}
}
