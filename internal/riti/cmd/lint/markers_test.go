// Copyright 2026 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package lint_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestCLIOutputMarkers(t *testing.T) {
	dir := t.TempDir()
	writeFixture(t, dir, "invalid.yaml", invalidComponent)
	for _, tc := range []struct {
		name, noColor string
		flag          bool
	}{
		{name: "default_plain"},
		{name: "environment_plain", noColor: "1"},
		{name: "flag_plain", flag: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args := []string{"lint", "-p", "1"}
			if tc.flag {
				args = append(args, "--no-color")
			}
			args = append(args, filepath.Join(dir, "invalid.yaml"))
			cmd := exec.Command(binPath, args...)
			for _, entry := range os.Environ() {
				if !strings.HasPrefix(entry, "NO_COLOR=") {
					cmd.Env = append(cmd.Env, entry)
				}
			}
			home := authenticatedHome(t)
			cmd.Env = append(cmd.Env, "NO_COLOR="+tc.noColor, "HOME="+home, "USERPROFILE="+home)
			output, err := cmd.CombinedOutput()
			if exit, ok := err.(*exec.ExitError); !ok || exit.ExitCode() != 1 {
				t.Fatalf("CLI: %v\n%s", err, output)
			}
			if !strings.Contains(string(output), "  ERROR invalid.yaml:4  metadata.name") {
				t.Fatalf("expected a plain severity label in %s", output)
			}
		})
	}
}
