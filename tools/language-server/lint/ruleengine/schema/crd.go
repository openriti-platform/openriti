// Copyright 2026 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package schema

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
	extv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	structural "k8s.io/apiextensions-apiserver/pkg/apiserver/schema"
	crdcel "k8s.io/apiextensions-apiserver/pkg/apiserver/schema/cel"
	"k8s.io/apiextensions-apiserver/pkg/apiserver/schema/defaulting"
	"k8s.io/apiextensions-apiserver/pkg/apiserver/schema/listtype"
	"k8s.io/apiextensions-apiserver/pkg/apiserver/validation"
	kjson "k8s.io/apimachinery/pkg/util/json"
	"k8s.io/apimachinery/pkg/util/validation/field"
	celconfig "k8s.io/apiserver/pkg/apis/cel"
	sigyaml "sigs.k8s.io/yaml"

	"github.com/openriti-platform/openriti/tools/language-server/crdschema"
	"github.com/openriti-platform/openriti/tools/language-server/lint/ruleengine"
)

type CRD struct {
	Fields     *FieldSchema
	structural *structural.Structural
	openAPI    validation.SchemaValidator
	cel        *crdcel.Validator
}

func NewCRD(def crdschema.Definition, apiVersion, kind string) (*CRD, error) {
	internal, structure, err := crdschema.Structural(def.OpenAPI)
	if err != nil {
		return nil, err
	}
	validator, _, err := validation.NewSchemaValidator(internal)
	if err != nil {
		return nil, err
	}
	fields := fieldsFromCRD(def.OpenAPI)
	if fields.Properties == nil {
		fields.Properties = make(map[string]*FieldSchema)
	}
	fields.Properties["apiVersion"] = &FieldSchema{Type: "string", Required: true, Default: apiVersion}
	fields.Properties["kind"] = &FieldSchema{Type: "string", Required: true, Default: kind}
	fields.Properties["metadata"] = editorMetadata(kind, def.Scope)
	return &CRD{
		Fields: fields, structural: structure, openAPI: validator,
		cel: crdcel.NewValidator(structure, true, celconfig.PerCallLimit),
	}, nil
}

func fieldsFromCRD(props *extv1.JSONSchemaProps) *FieldSchema {
	if props == nil {
		return nil
	}
	f := &FieldSchema{
		Type: props.Type, Pattern: props.Pattern, Nullable: props.Nullable, IntOrString: props.XIntOrString,
		Minimum: props.Minimum, Format: props.Format, ExclusiveMinimum: props.ExclusiveMinimum,
		Preserve: props.XPreserveUnknownFields != nil && *props.XPreserveUnknownFields,
	}
	if props.Default != nil {
		var value any
		if json.Unmarshal(props.Default.Raw, &value) == nil {
			f.Default = normalizeDefault(value)
		}
	}
	if props.MinLength != nil {
		f.MinLength = int(*props.MinLength)
	}
	if props.MaxLength != nil {
		f.MaxLength = int(*props.MaxLength)
	}
	for _, enum := range props.Enum {
		var value string
		if json.Unmarshal(enum.Raw, &value) == nil {
			f.Enum = append(f.Enum, value)
		}
	}
	if props.Items != nil {
		f.Items = fieldsFromCRD(props.Items.Schema)
	}
	if props.AdditionalProperties != nil {
		f.Additional = fieldsFromCRD(props.AdditionalProperties.Schema)
		f.AllowAdditional = props.AdditionalProperties.Allows
	}
	if len(props.Properties) != 0 {
		f.Properties = make(map[string]*FieldSchema, len(props.Properties))
		for key, child := range props.Properties {
			value := fieldsFromCRD(&child)
			value.Required = slices.Contains(props.Required, key)
			f.Properties[key] = value
		}
	}
	return f
}

// Kubernetes supplies ObjectMeta separately from the CRD's resource fields.
// Keep the editor-facing ObjectMeta projection used by the existing tools.
func editorMetadata(kind string, scope extv1.ResourceScope) *FieldSchema {
	fields := map[string]*FieldSchema{
		"name": {Type: "string"}, "annotations": {Type: "object", Preserve: true},
	}
	if kind != "Workflow" {
		fields["uid"] = &FieldSchema{Type: "string"}
		fields["creationTimestamp"] = &FieldSchema{Type: "string"}
	}
	if scope == extv1.NamespaceScoped {
		fields["namespace"] = &FieldSchema{Type: "string"}
	}
	if scope == extv1.NamespaceScoped || kind == "ClusterProjectType" || kind == "ClusterWorkflow" {
		fields["labels"] = &FieldSchema{Type: "object", Preserve: true}
	}
	return &FieldSchema{Type: "object", Properties: fields}
}

var crdPathPart = regexp.MustCompile(`[^.\[\]]+|\[[^\]]*\]`)

// fieldNode maps a Kubernetes field path back to its nearest YAML value.
func fieldNode(root *yaml.Node, path string) *yaml.Node {
	node := root
	for _, part := range crdPathPart.FindAllString(path, -1) {
		key := strings.Trim(part, "[]")
		var next *yaml.Node
		switch node.Kind {
		case yaml.MappingNode:
			for i := 0; i+1 < len(node.Content); i += 2 {
				if node.Content[i].Value == key {
					next = node.Content[i+1]
					break
				}
			}
		case yaml.SequenceNode:
			if index, err := strconv.Atoi(key); err == nil && index >= 0 && index < len(node.Content) {
				next = node.Content[index]
			}
		}
		if next == nil {
			break
		}
		node = next
	}
	return node
}

// Validate keeps the source-aware structural diagnostics and uses Kubernetes
// validators for constraints that require the full CRD schema.
func (c *CRD) Validate(ctx context.Context, root *yaml.Node, prefix string) ruleengine.Diagnostics {
	diags := Validate(root, c.Fields, prefix)
	if root == nil || root.Kind != yaml.MappingNode {
		return diags
	}
	raw, err := yaml.Marshal(root)
	if err != nil {
		return append(diags, ruleengine.Diagnostic{Range: nodeRange(root), Severity: ruleengine.SeverityError, Code: "crd-invalid-value", Message: fmt.Sprintf("read CRD resource: %v", err)})
	}
	data, err := sigyaml.YAMLToJSON(raw)
	if err != nil {
		return append(diags, ruleengine.Diagnostic{Range: nodeRange(root), Severity: ruleengine.SeverityError, Code: "crd-invalid-value", Message: fmt.Sprintf("decode CRD resource: %v", err)})
	}
	var object map[string]any
	if err := kjson.Unmarshal(data, &object); err != nil {
		return append(diags, ruleengine.Diagnostic{Range: nodeRange(root), Severity: ruleengine.SeverityError, Code: "crd-invalid-value", Message: fmt.Sprintf("decode CRD resource: %v", err)})
	}
	defaulting.Default(object, c.structural)
	openAPIErrors := validation.ValidateCustomResource(nil, object, c.openAPI)
	for _, issue := range openAPIErrors {
		node := fieldNode(root, issue.Field)
		position := nodeRange(node)
		code := "invalid-" + prefix + "." + issue.Field
		current := slices.ContainsFunc(diags, func(d ruleengine.Diagnostic) bool {
			return d.Range.Start == position.Start && (d.Code == code || strings.HasPrefix(d.Code, "empty-") || strings.HasPrefix(d.Code, "missing-"))
		})
		if issue.Type == field.ErrorTypeRequired {
			requiredCode := "missing-" + prefix + "." + issue.Field
			current = current || slices.ContainsFunc(diags, func(d ruleengine.Diagnostic) bool { return d.Code == requiredCode })
			code = requiredCode
		}
		if !current {
			diags = append(diags, ruleengine.Diagnostic{Range: position, Severity: ruleengine.SeverityError, Code: code, Message: issue.Error()})
		}
	}
	for _, issue := range listtype.ValidateListSetsAndMaps(nil, c.structural, object) {
		diags = append(diags, ruleengine.Diagnostic{Range: nodeRange(fieldNode(root, issue.Field)), Severity: ruleengine.SeverityError, Code: "crd-list-invalid", Message: issue.Error()})
	}
	if c.cel != nil && len(openAPIErrors) == 0 {
		if ctx == nil {
			ctx = context.Background()
		}
		errs, _ := c.cel.Validate(ctx, nil, c.structural, object, nil, celconfig.RuntimeCELCostBudget)
		for _, issue := range errs {
			diags = append(diags, ruleengine.Diagnostic{Range: nodeRange(fieldNode(root, issue.Field)), Severity: ruleengine.SeverityError, Code: "crd-cel-validation", Message: issue.Error()})
		}
	}
	return diags
}
