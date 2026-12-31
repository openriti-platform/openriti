// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package component

import (
	"reflect"
	"regexp"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
	extv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	"k8s.io/apimachinery/pkg/util/json"

	"github.com/openriti-platform/openriti/internal/schema"
)

// TestOneOfExamplesMatchTheirSchema checks that the value written for a oneOf field is
// accepted by the field's own schema, both as an active field and once uncommented.
func TestOneOfExamplesMatchTheirSchema(t *testing.T) {
	tests := map[string]string{
		"empty object option":         `{oneOf: [{title: None, type: object, maxProperties: 0}, {type: integer}]}`,
		"option without a type":       `{type: object, oneOf: [{title: None, maxProperties: 0}, {required: [a], properties: {a: {type: string}}}]}`,
		"option with only required":   `{type: object, oneOf: [{required: [cluster]}, {required: [region]}]}`,
		"allowed values in an option": `{oneOf: [{type: object, required: [mode], properties: {mode: {type: string, enum: [http]}}}, {type: integer}]}`,
		"default in an option":        `{oneOf: [{type: object, required: [port], properties: {port: {type: integer, minimum: 1, default: 80}}}, {type: integer}]}`,
		"nested oneOf":                `{oneOf: [{type: object, properties: {a: {oneOf: [{type: integer}, {type: string}]}}}, {type: string}]}`,
		"array of objects":            `{oneOf: [{type: array, items: {type: object, required: [mode], properties: {mode: {enum: [x]}}}}, {type: string}]}`,
		"nested arrays":               `{oneOf: [{type: array, enum: [[[1], [2]]]}, {type: string}]}`,
		"array items":                 `{type: array, items: {oneOf: [{type: object, maxProperties: 0}, {type: integer}]}}`,
		"array of arrays":             `{type: array, items: {type: array, items: {oneOf: [{type: integer}, {type: string}]}}}`,
		"field of an array item":      `{type: array, items: {type: object, required: [v], properties: {v: {oneOf: [{type: object, required: [a], properties: {a: {type: string}}}, {type: integer}]}}}}`,
		"map values":                  `{type: object, additionalProperties: {oneOf: [{type: object, required: [a]}, {type: integer}]}}`,
		"field of a map value":        `{type: object, additionalProperties: {type: object, required: [v], properties: {v: {oneOf: [{type: object, required: [a]}, {type: integer}]}}}}`,
		"typed field":                 `{type: string, oneOf: [{title: Public, enum: [public]}, {title: Private, enum: [private]}]}`,
		"typed array":                 `{type: array, items: {type: integer}, oneOf: [{minItems: 1}, {maxItems: 0}]}`,
		"default":                     `{default: {a: "1"}, oneOf: [{type: object, required: [a], properties: {a: {type: string}}}, {type: integer}]}`,
		"items without a type":        `{oneOf: [{items: {oneOf: [{type: string}, {type: integer}]}}, {type: boolean}]}`,
		"values without a type":       `{oneOf: [{additionalProperties: {oneOf: [{type: string}, {type: integer}]}}, {type: boolean}]}`,
		"items on another type":       `{oneOf: [{type: string, items: {oneOf: [{type: string}, {type: integer}]}}, {type: boolean}]}`,
		"option inside another":       `{oneOf: [{type: object, required: [a], properties: {a: {type: string}, b: {type: string}}}, {type: object, required: [b]}]}`,
		"fields without a type":       `{properties: {a: {type: string}, b: {type: string}}, oneOf: [{type: object, required: [a]}, {type: object, required: [b]}]}`,
		"fields and options inside":   `{oneOf: [{type: object, required: [n], properties: {n: {type: object, properties: {a: {type: string}, b: {type: string}}, oneOf: [{required: [a]}, {required: [b]}]}}}, {type: integer}]}`,
		"allowed value in two":        `{oneOf: [{type: string, enum: [a, b]}, {type: string, enum: [a, c]}]}`,
		"fields in array items":       `{type: array, items: {type: object, properties: {a: {type: string}, b: {type: string}}, oneOf: [{type: object, required: [a]}, {type: object, required: [b]}]}}`,
		"fields in map values":        `{type: object, additionalProperties: {type: object, properties: {a: {type: string}, b: {type: string}}, oneOf: [{required: [a]}, {required: [b]}]}}`,
		"line break in a field name":  `{oneOf: [{type: object, required: ["a\nb"], properties: {"a\nb": {type: string}}}, {type: integer}]}`,
		"line breaks in descriptions": `{description: "Select.\nThen set it.", oneOf: [{title: "A\nB", type: object, required: [a], properties: {a: {type: string, description: "x\ny"}}}, {type: integer}]}`,
		"allowed values around them":  `{type: string, enum: [a, b], oneOf: [{type: string, enum: [a, b]}, {type: string, enum: [a, c]}]}`,
		"option that always clashes":  `{oneOf: [{type: integer}, {type: number}, {type: string}]}`,
		"option with a pattern":       `{oneOf: [{type: string, pattern: "^[0-9]+$"}, {type: object, required: [ref], properties: {ref: {type: string}}}]}`,
		"fields around the options":   `{type: object, properties: {a: {type: string}, b: {type: string}}, oneOf: [{required: [a]}, {required: [b]}]}`,
		"required fields around them": `{type: object, required: [n], properties: {n: {type: integer}, a: {type: string}, b: {type: string}}, oneOf: [{required: [a]}, {required: [b]}]}`,
		"empty array":                 `{oneOf: [{type: array, enum: [[]]}, {type: string}]}`,
		"string with a colon":         `{oneOf: [{type: string, enum: ["a: b"]}, {type: integer}]}`,
		"string with a comment":       `{oneOf: [{type: string, enum: ["a # b"]}, {type: integer}]}`,
		"string like a boolean":       `{oneOf: [{type: string, enum: ["true"]}, {type: boolean}]}`,
		"string like a number":        `{oneOf: [{type: string, enum: ["1.10"]}, {type: number}]}`,
		"string with line breaks":     `{oneOf: [{type: string, enum: ["a\nb"]}, {type: integer}]}`,
		"string with controls":        `{oneOf: [{type: string, enum: ["a\N\x7fb"]}, {type: integer}]}`,
		"empty string":                `{oneOf: [{type: string, enum: [""]}, {type: integer}]}`,
		"string with quotes":          `{oneOf: [{type: string, enum: ["\"a\" <b>"]}, {type: integer}]}`,
		"key that needs quotes":       `{oneOf: [{type: object, required: ["a: b"], properties: {"a: b": {type: string}}}, {type: integer}]}`,
	}

	// Inside an optional object, items and values with fields are left empty, with or without oneOf.
	leftEmpty := map[string]bool{"field of an array item": true, "field of a map value": true}
	// An optional object with its own fields lists all of them to choose from.
	listsFields := map[string]bool{"fields around the options": true, "required fields around them": true}

	comment := regexp.MustCompile(`(?m)^( *)# `)
	for name, field := range tests {
		t.Run(name, func(t *testing.T) {
			docs := []string{
				`{type: object, required: [choice], properties: {choice: ` + field + `}}`,
			}
			if !listsFields[name] {
				docs = append(docs, `{type: object, properties: {choice: `+field+`}}`)
			}
			if !listsFields[name] && !leftEmpty[name] {
				docs = append(docs, `{type: object, properties: {outer: {type: object, properties: {choice: `+field+`}}}}`)
			}
			for _, doc := range docs {
				var raw map[string]any
				if err := yaml.Unmarshal([]byte(doc), &raw); err != nil {
					t.Fatal(err)
				}
				props := &extv1.JSONSchemaProps{}
				if err := remarshal(raw, props); err != nil {
					t.Fatal(err)
				}
				jsonSchema, defaults, err := ApplyDefaultsToSchema(props)
				if err != nil {
					t.Fatal(err)
				}

				b := NewYAMLBuilder()
				NewFieldRenderer(true, true, false).RenderFields(b, jsonSchema, defaults, 0)
				out, err := b.Encode()
				if err != nil {
					t.Fatal(err)
				}
				var values map[string]any
				if err := yaml.Unmarshal([]byte(comment.ReplaceAllString(out, "$1")), &values); err != nil {
					t.Fatalf("invalid YAML: %v\n%s", err, out)
				}
				choice, ok := values["choice"]
				if outer, isMap := values["outer"].(map[string]any); isMap {
					choice, ok = outer["choice"]
				}
				if !ok {
					t.Fatalf("no choice in:\n%s", out)
				}
				// Decode the value the way the API server does.
				data, err := json.Marshal(map[string]any{"choice": choice})
				if err != nil {
					t.Fatal(err)
				}
				var full map[string]any
				if err := json.Unmarshal(data, &full); err != nil {
					t.Fatal(err)
				}
				required := &extv1.JSONSchemaProps{Type: typeObject, Required: []string{"choice"}, Properties: map[string]extv1.JSONSchemaProps{}}
				if outer, nested := props.Properties["outer"]; nested {
					required.Properties["choice"] = outer.Properties["choice"]
				} else {
					required.Properties["choice"] = props.Properties["choice"]
				}
				if err := schema.ValidateWithJSONSchema(full, required); err != nil {
					t.Errorf("the example is rejected: %v\n%s", err, out)
				}
			}
		})
	}
}

// TestOneOfKeepsDefaults checks that a default is shown instead of an example, also when
// it comes from the object around the field.
func TestOneOfKeepsDefaults(t *testing.T) {
	choice := `{type: string, oneOf: [{enum: [public]}, {enum: [private]}]}`
	choices := `{type: array, items: {oneOf: [{type: string}, {type: integer}]}}`
	for name, doc := range map[string]string{
		"empty array":     `{type: object, properties: {config: {type: object, default: {choice: []}, properties: {choice: ` + choices + `}}}}`,
		"optional object": `{type: object, properties: {config: {type: object, default: {choice: private}, properties: {choice: ` + choice + `}}}}`,
		"required object": `{type: object, required: [config], properties: {config: {type: object, default: {choice: private}, required: [choice], properties: {choice: ` + choice + `}}}}`,
	} {
		t.Run(name, func(t *testing.T) {
			var raw map[string]any
			if err := yaml.Unmarshal([]byte(doc), &raw); err != nil {
				t.Fatal(err)
			}
			props := &extv1.JSONSchemaProps{}
			if err := remarshal(raw, props); err != nil {
				t.Fatal(err)
			}
			jsonSchema, defaults, err := ApplyDefaultsToSchema(props)
			if err != nil {
				t.Fatal(err)
			}
			b := NewYAMLBuilder()
			NewFieldRenderer(true, true, true).RenderFields(b, jsonSchema, defaults, 0)
			out, err := b.Encode()
			if err != nil {
				t.Fatal(err)
			}
			if !regexp.MustCompile(`choice: (private|\[\])( |\n|$)`).MatchString(out) {
				t.Errorf("the default is missing:\n%s", out)
			}
		})
	}
}

// TestArrayDefaultWithObjects checks that objects in the default of an array are not
// written as strings.
func TestArrayDefaultWithObjects(t *testing.T) {
	routes := `routes: {type: array, default: [{choice: {a: x}, tags: [b], visibility: private}], items: {type: object, properties: {
		choice: {oneOf: [{type: object, required: [a], properties: {a: {type: string}}}, {type: integer}]},
		tags: {type: array, items: {type: string}},
		visibility: {type: string, oneOf: [{enum: [public]}, {enum: [private]}]}}}}`
	want := map[string]any{"routes": []any{map[string]any{"choice": map[string]any{"a": "x"}, "tags": []any{"b"}, "visibility": "private"}}}
	t.Run("field", func(t *testing.T) {
		checkArrayDefault(t, `{type: object, properties: {`+routes+`}}`, want)
	})
	t.Run("in an optional object", func(t *testing.T) {
		checkArrayDefault(t, `{type: object, properties: {spec: {type: object, properties: {`+routes+`}}}}`, map[string]any{"spec": want})
	})
}

// checkArrayDefault renders a schema and compares the YAML, with its comments opened, to want.
func checkArrayDefault(t *testing.T, doc string, want map[string]any) {
	t.Helper()
	props := &extv1.JSONSchemaProps{}
	var raw map[string]any
	if err := yaml.Unmarshal([]byte(doc), &raw); err != nil {
		t.Fatal(err)
	}
	if err := remarshal(raw, props); err != nil {
		t.Fatal(err)
	}
	jsonSchema, defaults, err := ApplyDefaultsToSchema(props)
	if err != nil {
		t.Fatal(err)
	}
	b := NewYAMLBuilder()
	NewFieldRenderer(true, true, false).RenderFields(b, jsonSchema, defaults, 0)
	out, err := b.Encode()
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := yaml.Unmarshal([]byte(regexp.MustCompile(`(?m)^( *)# `).ReplaceAllString(out, "$1")), &got); err != nil {
		t.Fatalf("invalid YAML: %v\n%s", err, out)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v:\n%s", got, want, out)
	}
	for _, options := range []string{"one of: {a}, integer", `visibility: private # one of: "public", "private"`} {
		if !strings.Contains(out, options) {
			t.Errorf("%s is missing:\n%s", options, out)
		}
	}
}

// TestFieldDescriptionWithLineBreaks checks that a description stays in its comment.
func TestFieldDescriptionWithLineBreaks(t *testing.T) {
	props := &extv1.JSONSchemaProps{Type: typeObject, Required: []string{"name"}, Properties: map[string]extv1.JSONSchemaProps{
		"name": {Type: typeString, Description: "First line.\nSecond line."},
	}}
	b := NewYAMLBuilder()
	NewFieldRenderer(true, true, false).RenderFields(b, props, map[string]any{}, 0)
	out, err := b.Encode()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(out, " # First line. Second line.\n") {
		t.Errorf("got:\n%s", out)
	}
}

// TestRenderParameters_OneOf checks parameters whose schema has its options at the top.
func TestRenderParameters_OneOf(t *testing.T) {
	tests := map[string]struct {
		schema, want string
		allFields    bool
		structural   bool
	}{
		"fields in the options": {
			schema: `{type: object, oneOf: [{title: A, type: object, required: [a], properties: {a: {type: string}}}, {title: B, type: object, required: [b], properties: {b: {type: string}}}]}`,
			want:   "parameters: # one of: A {a}, B {b}\n  a: example\n",
		},
		"fields around the options": {
			schema: `{type: object, properties: {a: {type: string}, b: {type: string}}, oneOf: [{required: [a]}, {required: [b]}]}`,
			want:   "parameters: # one of: {a}, {b}\n  a: example\n",
		},
		"met by a default": {
			schema: `{type: object, properties: {a: {type: string, default: x}, b: {type: string}}, oneOf: [{required: [a]}, {required: [b]}]}`,
			want:   "parameters: # one of: {a}, {b}\n  # a: x\n",
		},
		"optional objects around the options": {
			schema: `{type: object, properties: {a: {type: object, properties: {x: {type: string}}}, b: {type: string}}, oneOf: [{title: A, type: object, required: [a]}, {title: B, type: object, required: [b]}]}`,
			want:   "parameters: # one of: A {a}, B {b}\n  a: {}\n",
		},
		"optional arrays around the options": {
			schema: `{type: object, properties: {a: {type: array, items: {type: string}}, b: {type: string}}, oneOf: [{required: [a]}, {required: [b]}]}`,
			want:   "parameters: # one of: {a}, {b}\n  a: []\n",
		},
		"optional objects in a required one": {
			schema: `{type: object, required: [r], properties: {r: {type: object, properties: {a: {type: object, properties: {x: {type: string}}}, b: {type: string}}, oneOf: [{required: [a]}, {required: [b]}]}}}`,
			want:   "parameters:\n  r: # one of: {a}, {b}\n    a: {}\n",
		},
		"default of the object around them": {
			schema: `{type: object, required: [config], properties: {config: {type: object, default: {choice: {region: eu}}, required: [choice], properties: {
				choice: {type: object, properties: {region: {type: string}, cluster: {type: string}}, oneOf: [{required: [region]}, {required: [cluster]}]}}}}}`,
			want: "parameters:\n  config:\n    choice: # one of: {region}, {cluster}\n      region: eu\n",
		},
		"empty object in the default around them": {
			schema: `{type: object, required: [config], properties: {config: {type: object, default: {choice: {b: {}}}, required: [choice], properties: {
				choice: {type: object, properties: {a: {type: object, properties: {x: {type: string}}}, b: {type: object, properties: {x: {type: string}}}},
					oneOf: [{required: [a]}, {required: [b]}]}}}}}`,
			want: "parameters:\n  config:\n    choice: # one of: {a}, {b}\n      b: {}\n",
		},
		"objects in both options": {
			schema: `{type: object, properties: {a: {type: object, properties: {x: {type: string}}}, b: {type: object, properties: {x: {type: string}}}}, oneOf: [{required: [a]}, {required: [b]}]}`,
			want:   "parameters: # one of: {a}, {b}\n  a: {}\n",
		},
		"no option needs a field": {
			schema: `{type: object, properties: {a: {type: object, properties: {x: {type: string}}}, b: {type: string}}, oneOf: [{required: [b]}, {not: {required: [b]}}]}`,
			want:   "parameters: {} # one of: {b}, option 2\n",
		},
		"met by an empty default": {
			schema: `{type: object, properties: {a: {type: object, default: {}, properties: {x: {type: string, default: y}}}, b: {type: string}}, oneOf: [{required: [a]}, {required: [b]}]}`,
			want:   "parameters: # one of: {a}, {b}\n  # a:\n    # x: y\n",
		},
		"default at the top": {
			schema: `{type: object, default: {a: custom}, properties: {a: {type: string}, b: {type: string}, extra: {type: object, properties: {x: {type: string}}}}, oneOf: [{required: [a]}, {required: [b]}]}`,
			want:   "parameters: # one of: {a}, {b}\n  a: custom\n",
		},
		"optional field beside the options": {
			schema:    `{type: object, properties: {a: {type: string}, b: {type: string}, notes: {type: string, description: Free text}}, oneOf: [{required: [a]}, {required: [b]}]}`,
			allFields: true,
			want:      "parameters: # one of: {a}, {b}\n  a: example\n  # notes: example # Free text\n",
		},
		"optional field beside the options, not asked for": {
			schema: `{type: object, properties: {a: {type: string}, b: {type: string}, notes: {type: string}}, oneOf: [{required: [a]}, {required: [b]}]}`,
			want:   "parameters: # one of: {a}, {b}\n  a: example\n",
		},
		"optional field beside an empty option": {
			schema:    `{type: object, required: ["a\nb"], properties: {"a\nb": {properties: {notes: {type: string}}, oneOf: [{title: None, type: object, default: {}}, {type: integer}]}}}`,
			allFields: true,
			want:      "parameters:\n  \"a\\nb\": {} # one of: None {}, integer\n  # \"a\\nb\":\n    # notes: example\n",
		},
		"optional field beside an empty option, with structural comments": {
			schema:     `{type: object, required: [a], properties: {a: {properties: {notes: {type: string}}, oneOf: [{title: None, type: object, default: {}}, {type: integer}]}}}`,
			allFields:  true,
			structural: true,
			want:       "parameters:\n\n  # Empty object, or customize:\n  a: {} # one of: None {}, integer\n  # a:\n    # notes: example\n",
		},
		"default that matches another option": {
			schema: `{type: object, required: [id], properties: {id: {type: string}, a: {type: string, default: x}, b: {type: string}}, oneOf: [{required: [b]}, {required: [a]}]}`,
			want:   "parameters: # one of: {b}, {a}\n  a: x\n  id: example\n",
		},
		"default inside an option": {
			schema: `{type: object, oneOf: [{required: [v], properties: {v: {type: object, default: {}, properties: {a: {type: string, default: x}}, oneOf: [{required: [a]}]}}}]}`,
			want:   "parameters: # one of: {v: {a}}\n  v:\n    a: x\n",
		},
		"default beside the options": {
			schema: `{type: object, properties: {a: {type: string}, b: {type: string}, size: {type: integer, default: 3}}, oneOf: [{required: [a]}, {required: [b]}]}`,
			want:   "parameters: # one of: {a}, {b}\n  a: example\n  # size: 3\n",
		},
		"field name that needs quotes": {
			schema: `{type: object, required: ["a: b"], properties: {"a: b": {oneOf: [{type: integer}, {type: string}]}}}`,
			want:   "parameters:\n  \"a: b\": 0 # one of: integer, string\n",
		},
		"large number as a default": {
			schema: `{type: object, required: [count], properties: {count: {oneOf: [{type: integer, default: 9007199254740993}, {type: string}]}}}`,
			want:   "parameters:\n  count: 9007199254740993 # one of: integer, string\n",
		},
		"large number as an allowed value": {
			schema: `{type: object, required: [count], properties: {count: {type: integer, oneOf: [{enum: [1, 9007199254740993]}, {enum: [1]}]}}}`,
			want:   "parameters:\n  count: 9007199254740993 # one of: 1 or 9007199254740993, 1\n",
		},
		"spaces in an allowed value": {
			schema: `{type: object, required: [c], properties: {c: {oneOf: [{type: string, enum: ["a  b"]}, {type: integer}]}}}`,
			want:   "parameters:\n  c: a  b # one of: \"a  b\", integer\n",
		},
		"optional field in an option, not asked for": {
			schema: `{type: object, required: [c], properties: {c: {oneOf: [{title: A, type: object, required: [name], properties: {name: {type: string}, enabled: {type: boolean}}}, {type: integer}]}}}`,
			want:   "parameters:\n  c: # one of: A {enabled, name}, integer\n    name: example\n",
		},
		"optional field in an option": {
			schema:    `{type: object, required: [c], properties: {c: {oneOf: [{title: A, type: object, required: [name], properties: {name: {type: string}, enabled: {type: boolean}}}, {type: integer}]}}}`,
			allFields: true,
			want:      "parameters:\n  c: # one of: A {enabled, name}, integer\n    enabled: false\n    name: example\n",
		},
		"optional field that an option cannot do without": {
			schema: `{type: object, required: [c], properties: {c: {oneOf: [{type: object, minProperties: 1, properties: {a: {type: string}}}, {type: integer}]}}}`,
			want:   "parameters:\n  c: # one of: {a}, integer\n    a: example\n",
		},
		"no parameters": {schema: `{type: object}`, want: ""},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			var raw map[string]any
			if err := yaml.Unmarshal([]byte(tt.schema), &raw); err != nil {
				t.Fatal(err)
			}
			props := &extv1.JSONSchemaProps{}
			if err := remarshal(raw, props); err != nil {
				t.Fatal(err)
			}
			jsonSchema, defaults, err := ApplyDefaultsToSchema(props)
			if err != nil {
				t.Fatal(err)
			}
			b := NewYAMLBuilder()
			NewFieldRenderer(true, tt.allFields, tt.structural).RenderParameters(b, jsonSchema, defaults)
			out, err := b.Encode()
			if err != nil {
				t.Fatal(err)
			}
			if out != tt.want {
				t.Errorf("got:\n%s\nwant:\n%s", out, tt.want)
			}
		})
	}
}
