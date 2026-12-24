package schemaval

import (
	"strings"
	"testing"
)

func TestValidateSchemaKeywordHelpersRejectInvalidValues(t *testing.T) {
	cases := []struct {
		name   string
		doc    any
		schema map[string]any
		want   string
	}{
		{"const", "x", map[string]any{"const": "y"}, "does not equal const"},
		{"enum", "x", map[string]any{"enum": []any{"a", "b"}}, "is not in enum"},
		{"anyOf", "x", map[string]any{"anyOf": []any{map[string]any{"const": "a"}}}, "does not match anyOf"},
		{"oneOf none", "x", map[string]any{"oneOf": []any{map[string]any{"const": "a"}}}, "want exactly 1"},
		{"oneOf many", "x", map[string]any{"oneOf": []any{map[string]any{"type": "string"}, map[string]any{"const": "x"}}}, "matches 2 oneOf"},
		{"not", "x", map[string]any{"not": map[string]any{"type": "string"}}, "must not match (not)"},
		{"if/then", "x", map[string]any{"if": map[string]any{"type": "string"}, "then": map[string]any{"const": "y"}}, "does not equal const"},
		{"if/else", 1.0, map[string]any{"if": map[string]any{"type": "string"}, "else": map[string]any{"const": "y"}}, "does not equal const"},
	}
	for _, tc := range cases {
		err := validateSchemaKeywords(tc.doc, tc.schema, tc.schema, "#", 0)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: got %v, want error containing %q", tc.name, err, tc.want)
		}
	}
}

func TestValidateSchemaKeywordHelpersAcceptValidValues(t *testing.T) {
	schema := map[string]any{
		"$ref":    "#/$defs/base",
		"const":   "x",
		"enum":    []any{"x", "y"},
		"type":    "string",
		"allOf":   []any{map[string]any{"minLength": 1.0}},
		"anyOf":   []any{map[string]any{"const": "x"}},
		"oneOf":   []any{map[string]any{"const": "x"}, map[string]any{"const": "z"}},
		"not":     map[string]any{"type": "number"},
		"if":      map[string]any{"type": "string"},
		"then":    map[string]any{"maxLength": 4.0},
		"else":    map[string]any{"type": "number"},
		"$defs":   map[string]any{"base": map[string]any{"type": "string"}},
		"minimum": 0.0,
	}
	if err := validateSchemaKeywords("x", schema, schema, "#", 0); err != nil {
		t.Fatalf("validateSchemaKeywords() = %v, want nil", err)
	}
}
