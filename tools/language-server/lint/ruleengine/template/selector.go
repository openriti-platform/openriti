// Copyright 2026 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package template

import (
	"strings"

	celvalidator "github.com/openriti-platform/openriti/tools/language-server/lint/cel-validator"
	"github.com/openriti-platform/openriti/tools/language-server/lint/ruleengine"
)

// celKinds are the kinds whose templates carry ${...} CEL expressions that the
// schema-aware validator type-checks. Cluster variants inherit the same
// context surface as their namespaced counterparts.
var celKinds = map[string]bool{
	celvalidator.KindComponentType:        true,
	celvalidator.KindClusterComponentType: true,
	celvalidator.KindTrait:                true,
	celvalidator.KindClusterTrait:         true,
	celvalidator.KindResourceType:         true,
	celvalidator.KindClusterResourceType:  true,
	celvalidator.KindWorkflow:             true,
	celvalidator.KindClusterWorkflow:      true,
}

// ResourceChecks connects the common rules to the embedded CRD registry.
func ResourceChecks() ruleengine.EnumRules {
	return ruleengine.EnumRules{
		ServesAPIVersion: SupportsAPIVersion,
		RecognizesKind:   RecognizesKind,
	}
}

// RulesForKind returns the validation rules for a given Kubernetes kind name
// in the active template version. If the kind has no specific rules, it
// returns nil.
func RulesForKind(kind string) []ruleengine.Rule {
	if !RecognizesKind(kind) {
		return nil
	}
	ks, registered := kindIndex[kind]
	if !registered {
		ks = kindSpec{kind: kind, prefix: strings.ToLower(kind), ruleName: strings.ToLower(kind) + "-rules"}
	}
	rules := []ruleengine.Rule{&SchemaRule{name: ks.ruleName, prefix: ks.prefix, kind: kind}}
	if celKinds[kind] {
		rules = append(rules, &ruleengine.CELRules{})
	}
	return rules
}

// AllKinds returns the sorted kinds from the selected release's CRD schemas.
func AllKinds() []string {
	return knownKinds()
}
