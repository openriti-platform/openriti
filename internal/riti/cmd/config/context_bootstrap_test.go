// Copyright 2027 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package config

import (
	"testing"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/require"
)

// invalidBootstrapBool simulates a boolean value whose stored text cannot be read.
type invalidBootstrapBool struct{}

func (invalidBootstrapBool) String() string   { return "invalid" }
func (invalidBootstrapBool) Set(string) error { return nil }
func (invalidBootstrapBool) Type() string     { return "bool" }

func TestShouldSkipContextBootstrap(t *testing.T) {
	for _, tc := range []struct {
		name       string
		annotation map[string]string
		flagType   string
		initial    bool
		args       []string
		want       bool
	}{
		{name: "no annotation"},
		{name: "unconditional", annotation: map[string]string{SkipContextBootstrapAnnotation: ""}, want: true},
		{name: "missing flag", flagType: "missing"},
		{name: "default false", flagType: "bool"},
		{name: "default true is not explicit", flagType: "bool", initial: true},
		{name: "enabled", flagType: "bool", args: []string{"--templates"}, want: true},
		{name: "explicit true", flagType: "bool", args: []string{"--templates=true"}, want: true},
		{name: "explicit false", flagType: "bool", args: []string{"--templates=false"}},
		{name: "last false wins", flagType: "bool", args: []string{"--templates=true", "--templates=false"}},
		{name: "last true wins", flagType: "bool", args: []string{"--templates=false", "--templates=true"}, want: true},
		{name: "wrong flag type", flagType: "string", args: []string{"--templates=true"}},
		{name: "unreadable flag value", flagType: "invalid", args: []string{"--templates=true"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cmd := &cobra.Command{Use: "test", Annotations: tc.annotation}
			if tc.flagType != "" {
				cmd.Annotations = map[string]string{SkipContextBootstrapAnnotation: "templates"}
			}
			switch tc.flagType {
			case "bool":
				cmd.Flags().Bool("templates", tc.initial, "")
			case "string":
				cmd.Flags().String("templates", "", "")
			case "invalid":
				cmd.Flags().Var(invalidBootstrapBool{}, "templates", "")
			}
			require.NoError(t, cmd.ParseFlags(tc.args))
			require.Equal(t, tc.want, ShouldSkipContextBootstrap(cmd))
		})
	}
}

func TestShouldSkipContextBootstrapInheritance(t *testing.T) {
	for _, tc := range []struct {
		name       string
		annotation string
		childOnly  bool
		shadow     bool
		args       []string
		want       bool
	}{
		{name: "unconditional parent", want: true},
		{name: "conditional parent enabled", annotation: "templates", args: []string{"--templates"}, want: true},
		{name: "conditional parent disabled", annotation: "templates", args: []string{"--templates=false"}},
		{name: "conditional parent not set", annotation: "templates"},
		{name: "child annotation uses inherited flag", annotation: "templates", childOnly: true,
			args: []string{"--templates"}, want: true},
		{name: "child shadows parent flag", annotation: "templates", shadow: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			parent := &cobra.Command{Use: "parent"}
			child := &cobra.Command{Use: "child"}
			parent.AddCommand(child)
			parent.PersistentFlags().Bool("templates", false, "")
			annotated := parent
			if tc.childOnly {
				annotated = child
			}
			annotated.Annotations = map[string]string{SkipContextBootstrapAnnotation: tc.annotation}
			if tc.shadow {
				require.NoError(t, parent.PersistentFlags().Set("templates", "true"))
				child.Flags().Bool("templates", false, "")
			}
			require.NoError(t, child.ParseFlags(tc.args))
			require.Equal(t, tc.want, ShouldSkipContextBootstrap(child))
		})
	}
}
