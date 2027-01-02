// Copyright 2026 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package template

import (
	"fmt"

	"github.com/openriti-platform/openriti/tools/language-server/lint/parser"
	"github.com/openriti-platform/openriti/tools/language-server/lint/ruleengine"
)

// SchemaRule validates a document against an embedded CRD schema. It is the
// shared implementation behind every kind returned by RulesForKind.
type SchemaRule struct {
	name   string
	prefix string
	kind   string
}

func (r *SchemaRule) Name() string { return r.name }

func (r *SchemaRule) Evaluate(doc *parser.DocumentNode) ruleengine.Diagnostics {
	if resource := resourceSchema(doc.APIVersion, r.kind); resource != nil {
		return resource.Validate(doc.ValidationContext, doc.Root, r.prefix)
	}
	if doc.Kind != r.kind || (doc.APIVersion != "" && !parser.IsOpenChoreoAPIVersion(doc.APIVersion)) {
		return nil
	}
	position := doc.Range.Start
	if field := doc.GetField("apiVersion"); field != nil {
		position = field.Range.Start
	}
	return ruleengine.Diagnostics{{
		Range: ruleengine.PointRange(position), Severity: ruleengine.SeverityError, Code: "crd-schema-unavailable",
		Message: fmt.Sprintf("no schema for %s %q in template %s", doc.APIVersion, r.kind, CurrentVersion()),
	}}
}
