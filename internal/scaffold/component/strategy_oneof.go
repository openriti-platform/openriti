// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package component

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
	extv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	utiljson "k8s.io/apimachinery/pkg/util/json"

	openritischema "github.com/openriti-platform/openriti/internal/schema"
)

// OneOfFieldStrategy handles fields that are described by oneOf options, as are their
// array items or map values. The value is an example of the first option, like the first
// value of an enum, and the field comment lists every option.
type OneOfFieldStrategy struct{}

// NewOneOfFieldStrategy creates a new oneOf field strategy.
func NewOneOfFieldStrategy() *OneOfFieldStrategy {
	return &OneOfFieldStrategy{}
}

// CanHandle returns true if the field takes its value from oneOf options. An object with
// its own properties is one only if it is required and its options ask for more than the
// object strategy would write.
func (s *OneOfFieldStrategy) CanHandle(ctx *FieldContext) bool {
	if usesOneOf(ctx.Schema) {
		return true
	}
	return ctx.IsObjectField() && len(ctx.Schema.OneOf) > 0 &&
		ctx.DetermineRenderMode() == RenderActive &&
		!isAccepted(withoutCommentedFields(ctx.GetValueAsMap(), ctx.Schema), ctx.Schema) &&
		isAccepted(generateExampleValueForOneOf(ctx.Schema, false), ctx.Schema)
}

// usesOneOf checks if a value of the schema, or the items or values in it, comes from
// oneOf options. An object with its own properties is rendered from those instead, which
// takes its type to be given.
func usesOneOf(schema *extv1.JSONSchemaProps) bool {
	return schema != nil && (len(schema.Properties) == 0 || schema.Type == "") && hasOneOf(schema)
}

// hasOneOf checks if a schema, or the items or values in it, has oneOf options.
func hasOneOf(schema *extv1.JSONSchemaProps) bool {
	if schema == nil {
		return false
	}
	return len(schema.OneOf) > 0 ||
		(len(schema.Properties) == 0 && (hasOneOf(itemsOf(schema)) || hasOneOf(valuesOf(schema))))
}

// itemsOf returns the schema of array items, or nil.
func itemsOf(schema *extv1.JSONSchemaProps) *extv1.JSONSchemaProps {
	if schema.Items == nil {
		return nil
	}
	return schema.Items.Schema
}

// valuesOf returns the schema of map values, or nil.
func valuesOf(schema *extv1.JSONSchemaProps) *extv1.JSONSchemaProps {
	if schema.AdditionalProperties == nil {
		return nil
	}
	return schema.AdditionalProperties.Schema
}

// Render generates YAML for a oneOf field.
func (s *OneOfFieldStrategy) Render(b *YAMLBuilder, ctx *FieldContext) {
	if ctx.ShouldOmitOptionalField() {
		return
	}

	s.renderValue(b, ctx, ctx.BuildFieldOptions(""))
}

// renderValue generates YAML for the value of a oneOf field, with its options as a comment.
func (s *OneOfFieldStrategy) renderValue(b *YAMLBuilder, ctx *FieldContext, opts []FieldOption) {
	opts = append(opts, WithLineComment(ctx.BuildFieldComment()))
	commented := ctx.DetermineRenderMode() == RenderCommented
	value := ctx.Value
	if value == nil || (len(ctx.Schema.Properties) > 0 && !isAccepted(value, ctx.Schema)) {
		value = generateExampleValueForOption(ctx.Schema)
		if !commented && !ctx.Renderer.includeAllFields {
			// Do not set fields that were not asked for, unless the options need them.
			if short := generateExampleValue(ctx.Schema, true); isAccepted(short, ctx.Schema) {
				value = short
			}
		}
	}
	valueNode := b.addValueField(ctx.Name, value, commented, opts...)

	object, ok := value.(map[string]any)
	if !ok {
		return
	}
	others := &yaml.Node{Kind: yaml.MappingNode}
	s.addOtherFields(&YAMLBuilder{current: others, commentedNodes: b.commentedNodes}, ctx, object)
	switch {
	case len(others.Content) == 0:
	case len(object) > 0 || commented:
		valueNode.Content = append(valueNode.Content, others.Content...)
	default:
		// With only comments in it the field would be null, so keep "field: {}" and list them
		// below, as the object strategy does.
		key := b.current.Content[len(b.current.Content)-2]
		key.HeadComment = NewObjectFieldStrategy(ctx.Renderer).buildEmptyObjectComment(key.HeadComment)
		b.addValueField(ctx.Name, object, true).Content = others.Content
	}
}

// addOtherFields adds the fields of an object that no option names and its value leaves
// out, as comments. As elsewhere, those without a default are only listed on request.
func (s *OneOfFieldStrategy) addOtherFields(b *YAMLBuilder, ctx *FieldContext, object map[string]any) {
	for _, name := range sortedPropertyNames(ctx.Schema.Properties) {
		prop := ctx.Schema.Properties[name]
		_, isWritten := object[name]
		isNamed := slices.ContainsFunc(ctx.Schema.OneOf, func(option extv1.JSONSchemaProps) bool {
			_, ok := option.Properties[name]
			return ok || slices.Contains(option.Required, name)
		})
		if isWritten || isNamed || (prop.Default == nil && !ctx.Renderer.includeAllFields) {
			continue
		}
		b.addValueField(name, generateExampleValueForOption(&prop), true, WithLineComment(ctx.Renderer.buildFieldComment(&prop)))
	}
}

// withoutCommentedFields returns what is left of the value of an object when the object
// strategy writes it: optional fields become comments, and only the default of the field
// itself still applies then.
func withoutCommentedFields(object map[string]any, schema *extv1.JSONSchemaProps) map[string]any {
	result := maps.Clone(object)
	for name, prop := range schema.Properties {
		value, ok := result[name]
		if !ok || (prop.Default != nil && !isEmptyDefault(prop.Default)) {
			continue
		}
		if prop.Default == nil && !slices.Contains(schema.Required, name) {
			delete(result, name)
			continue
		}
		switch v := value.(type) {
		case map[string]any:
			result[name] = withoutCommentedFields(v, &prop)
		case []any:
			itemSchema := itemsOf(&prop)
			if itemSchema == nil {
				continue
			}
			items := slices.Clone(v)
			for i, item := range items {
				if itemMap, ok := item.(map[string]any); ok {
					items[i] = withoutCommentedFields(itemMap, itemSchema)
				}
			}
			result[name] = items
		}
	}
	return result
}

// valueOrExample returns the defaulted value of a field, or an example if it has none.
func valueOrExample(value any, schema *extv1.JSONSchemaProps) any {
	if value == nil {
		return generateExampleValueForOption(schema)
	}
	return value
}

// addValueField adds a field whose value may be an object or array, not only a scalar.
// It returns the node of the value.
func (b *YAMLBuilder) addValueField(key string, value any, commented bool, opts ...FieldOption) *yaml.Node {
	keyNode := newStringNode(key)
	valueNode := newValueNode(value)
	for _, opt := range opts {
		opt(keyNode, valueNode)
	}
	if commented {
		b.commentedNodes[keyNode] = true
	}
	b.current.Content = append(b.current.Content, keyNode, valueNode)
	return valueNode
}

// newValueNode converts a decoded JSON value to a YAML node.
func newValueNode(value any) *yaml.Node {
	switch v := value.(type) {
	case map[string]any:
		node := &yaml.Node{Kind: yaml.MappingNode}
		for _, key := range sortedKeys(v) {
			node.Content = append(node.Content, newStringNode(key), newValueNode(v[key]))
		}
		return node
	case []any:
		return newJSONNode(v)
	case string:
		return newStringNode(v)
	default:
		return &yaml.Node{Kind: yaml.ScalarNode, Value: formatDefaultValue(value)}
	}
}

// newStringNode creates a node for a string, quoted when plain YAML would read it as
// something else, such as "true" or "a: b".
func newStringNode(s string) *yaml.Node {
	if out, err := yaml.Marshal(s); err == nil && string(out) == s+"\n" {
		return &yaml.Node{Kind: yaml.ScalarNode, Value: s}
	}
	return newJSONNode(s)
}

// newJSONNode creates a node that is written as JSON, which is also valid YAML.
func newJSONNode(value any) *yaml.Node {
	var buf bytes.Buffer
	encoder := json.NewEncoder(&buf)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(value); err != nil {
		return &yaml.Node{Kind: yaml.ScalarNode, Value: formatDefaultValue(value)}
	}
	return &yaml.Node{Kind: yaml.ScalarNode, Style: yaml.DoubleQuotedStyle, Value: escapeControls(strings.TrimSpace(buf.String()))}
}

// escapeControls escapes the control characters that JSON text may contain as they are.
// YAML reads U+0085 as a line break and rejects the others.
func escapeControls(text string) string {
	var b strings.Builder
	for _, r := range text {
		if r >= 0x7f && r <= 0x9f {
			fmt.Fprintf(&b, `\u%04x`, r)
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// oneOfComment describes the oneOf options of a schema, or of the items or values in it.
func oneOfComment(schema *extv1.JSONSchemaProps) string {
	if len(schema.OneOf) > 0 {
		return "one of: " + describeOneOf(schema.OneOf)
	}
	if items := itemsOf(schema); items != nil {
		if comment := oneOfComment(items); comment != "" {
			return "items " + comment
		}
	}
	if values := valuesOf(schema); values != nil {
		if comment := oneOfComment(values); comment != "" {
			return "values " + comment
		}
	}
	return ""
}

// describeOneOf lists oneOf options by title and fields, e.g. "None {}, TCP socket {tcpSocket: {port}}".
func describeOneOf(options []extv1.JSONSchemaProps) string {
	descriptions := make([]string, len(options))
	for i := range options {
		descriptions[i] = strings.TrimSpace(options[i].Title + " " + describeShape(&options[i]))
		if descriptions[i] == "" {
			descriptions[i] = fmt.Sprintf("option %d", i+1)
		}
	}
	return strings.Join(descriptions, ", ")
}

// describeShape describes what a schema accepts: its field names, allowed values or type.
func describeShape(schema *extv1.JSONSchemaProps) string {
	switch {
	case len(schema.Properties) > 0:
		fields := sortedPropertyNames(schema.Properties)
		for i, name := range fields {
			prop := schema.Properties[name]
			if len(prop.Properties) > 0 {
				fields[i] = name + ": " + describeShape(&prop)
			}
		}
		return "{" + strings.Join(fields, ", ") + "}"
	case len(schema.Required) > 0:
		return "{" + strings.Join(schema.Required, ", ") + "}"
	case len(schema.Enum) > 0:
		values := make([]string, len(schema.Enum))
		for i, e := range schema.Enum {
			values[i] = escapeControls(string(e.Raw))
		}
		return strings.Join(values, " or ")
	case schema.Type == typeObject:
		return "{}"
	default:
		return schema.Type
	}
}

// generateExampleValueForOption creates an example value for a oneOf option, from the
// defaults and allowed values in it. Options often leave out the type, as the schema
// around them or their properties imply it.
func generateExampleValueForOption(option *extv1.JSONSchemaProps) any {
	return generateExampleValue(option, false)
}

// generateExampleValue is generateExampleValueForOption, which can also leave out optional
// fields.
func generateExampleValue(option *extv1.JSONSchemaProps, skipOptional bool) any {
	for _, raw := range append(defaultOf(option), option.Enum...) {
		var value any
		if err := utiljson.Unmarshal(raw.Raw, &value); err == nil && (len(option.OneOf) == 0 || isAccepted(value, option)) {
			return value
		}
	}
	if len(option.OneOf) > 0 {
		return generateExampleValueForOneOf(option, skipOptional)
	}
	if len(option.Properties)+len(option.Required) > 0 && (option.Type == "" || option.Type == typeObject) {
		value := make(map[string]any, len(option.Properties))
		for _, name := range option.Required {
			value[name] = exampleValue
		}
		for name, prop := range option.Properties {
			if skipOptional && !slices.Contains(option.Required, name) {
				continue
			}
			value[name] = generateExampleValue(&prop, skipOptional)
		}
		return value
	}
	if items := itemsOf(option); items != nil && (option.Type == "" || option.Type == typeArray) {
		return []any{generateExampleValue(items, skipOptional)}
	}
	if values := valuesOf(option); values != nil && (option.Type == "" || option.Type == typeObject) {
		return map[string]any{"key1": generateExampleValue(values, skipOptional)}
	}
	return generateExampleValueForPlainType(option)
}

// generateExampleValueForOneOf creates an example of the first option that has one the
// schema accepts. An example of an option can match a second one too, which oneOf does
// not allow; another of its allowed values, or leaving out its optional fields, may help.
// With skipOptional the example without optional fields comes first.
func generateExampleValueForOneOf(schema *extv1.JSONSchemaProps, skipOptional bool) any {
	var first any
	for i := range schema.OneOf {
		option := schema.OneOf[i]
		if option.Type == "" {
			option.Type = schema.Type
		}
		if option.Items == nil {
			option.Items = schema.Items
		}
		if option.AdditionalProperties == nil {
			option.AdditionalProperties = schema.AdditionalProperties
		}
		fields := make(map[string]extv1.JSONSchemaProps)
		maps.Copy(fields, schema.Properties)
		maps.Copy(fields, option.Properties)
		option.Properties = fields
		option.Required = slices.Concat(schema.Required, option.Required)

		if skipOptional {
			if value := generateExampleValue(&option, true); isAccepted(value, schema) {
				return value
			}
		}
		value := generateExampleValueForOption(&option)
		if i == 0 {
			first = value
		}
		if isAccepted(value, schema) {
			return value
		}
		for _, raw := range option.Enum {
			var value any
			if err := utiljson.Unmarshal(raw.Raw, &value); err == nil && isAccepted(value, schema) {
				return value
			}
		}

		option.Properties = make(map[string]extv1.JSONSchemaProps, len(option.Required))
		for _, name := range option.Required {
			if field, ok := fields[name]; ok {
				option.Properties[name] = field
			}
		}
		if value := generateExampleValueForOption(&option); isAccepted(value, schema) {
			return value
		}
	}
	return first
}

// isAccepted checks a value against its schema the way the API server does. The value must
// be valid as it is, as defaults inside an option are never applied, and also with the
// defaults of the fields it leaves out, which can make it match another option.
func isAccepted(value any, schema *extv1.JSONSchemaProps) bool {
	data, err := utiljson.Marshal(map[string]any{"value": value})
	if err != nil {
		return false
	}
	var object map[string]any
	if err := utiljson.Unmarshal(data, &object); err != nil {
		return false
	}
	wrapper := &extv1.JSONSchemaProps{
		Type:       typeObject,
		Properties: map[string]extv1.JSONSchemaProps{"value": *schema},
	}
	if openritischema.ValidateWithJSONSchema(object, wrapper) != nil {
		return false
	}
	structural, err := schemaToStructural(wrapper)
	if err != nil {
		return true
	}
	return openritischema.ValidateWithJSONSchema(openritischema.ApplyDefaults(object, structural), wrapper) == nil
}

// defaultOf returns the default of a schema as a list of at most one value.
func defaultOf(schema *extv1.JSONSchemaProps) []extv1.JSON {
	if schema.Default == nil {
		return nil
	}
	return []extv1.JSON{*schema.Default}
}
