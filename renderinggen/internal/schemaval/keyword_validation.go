package schemaval

import "fmt"

// validateSchemaKeywords applies the keywords that do not depend on the
// instance's Go type: $ref, const, enum, type, and the boolean combinators.
func validateSchemaKeywords(doc any, schema, root map[string]any, path string, refDepth int) error {
	if err := validateRefKeyword(doc, schema, root, path, refDepth); err != nil {
		return err
	}
	if err := validateConstKeyword(doc, schema, path); err != nil {
		return err
	}
	if err := validateEnumKeyword(doc, schema, path); err != nil {
		return err
	}
	if err := validateType(doc, schema, path); err != nil {
		return err
	}
	if err := validateBooleanCombinators(doc, schema, root, path, refDepth); err != nil {
		return err
	}
	return validateConditionalKeywords(doc, schema, root, path, refDepth)
}

func validateRefKeyword(doc any, schema, root map[string]any, path string, refDepth int) error {
	ref, ok := schema["$ref"].(string)
	if !ok {
		return nil
	}
	if refDepth >= maxRefDepth {
		return fmt.Errorf("%s: $ref chain longer than %d (self-referential schema?)", path, maxRefDepth)
	}
	target, err := resolveRef(root, ref)
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	// Siblings of $ref are applied too (draft 2020-12), so the reference is
	// checked first and then the rest of THIS schema's keywords are applied
	// by returning to the caller — never by skipping them here.
	return validate(doc, target, root, path, refDepth+1)
}

func validateConstKeyword(doc any, schema map[string]any, path string) error {
	c, ok := schema["const"]
	if !ok || deepEqual(doc, c) {
		return nil
	}
	return fmt.Errorf("%s: value %v does not equal const %v", path, doc, c)
}

func validateEnumKeyword(doc any, schema map[string]any, path string) error {
	enum, ok := schema["enum"].([]any)
	if !ok {
		return nil
	}
	for _, e := range enum {
		if deepEqual(doc, e) {
			return nil
		}
	}
	return fmt.Errorf("%s: value %v is not in enum", path, doc)
}

func validateBooleanCombinators(doc any, schema, root map[string]any, path string, refDepth int) error {
	if err := validateAllOf(doc, schema, root, path, refDepth); err != nil {
		return err
	}
	if err := validateAnyOf(doc, schema, root, path, refDepth); err != nil {
		return err
	}
	if err := validateOneOf(doc, schema, root, path, refDepth); err != nil {
		return err
	}
	return validateNotKeyword(doc, schema, root, path, refDepth)
}

func validateAllOf(doc any, schema, root map[string]any, path string, refDepth int) error {
	list, ok := schema["allOf"].([]any)
	if !ok {
		return nil
	}
	for i, sub := range list {
		m, ok := sub.(map[string]any)
		if !ok {
			continue
		}
		if err := validate(doc, m, root, fmt.Sprintf("%s/%s[%d]", path, "allOf", i), refDepth); err != nil {
			return err
		}
	}
	return nil
}

func validateAnyOf(doc any, schema, root map[string]any, path string, refDepth int) error {
	list, ok := schema["anyOf"].([]any)
	if !ok {
		return nil
	}
	var lastErr error
	okAny := false
	for _, sub := range list {
		m, ok := sub.(map[string]any)
		if !ok {
			continue
		}
		if err := validate(doc, m, root, path, refDepth); err == nil {
			okAny = true
			break
		} else {
			lastErr = err
		}
	}
	if !okAny {
		return fmt.Errorf("%s: does not match anyOf: %v", path, lastErr)
	}
	return nil
}

func validateOneOf(doc any, schema, root map[string]any, path string, refDepth int) error {
	list, ok := schema["oneOf"].([]any)
	if !ok {
		return nil
	}
	matches := 0
	for _, sub := range list {
		m, ok := sub.(map[string]any)
		if !ok {
			continue
		}
		if err := validate(doc, m, root, path, refDepth); err == nil {
			matches++
		}
	}
	if matches != 1 {
		return fmt.Errorf("%s: matches %d oneOf branches, want exactly 1", path, matches)
	}
	return nil
}

func validateNotKeyword(doc any, schema, root map[string]any, path string, refDepth int) error {
	notSchema, ok := schema["not"].(map[string]any)
	if !ok {
		return nil
	}
	// Draft 2020-12: the instance is valid when it does NOT match this
	// subschema. A match (nil error) is the failure; a non-match is the
	// success, so the inner error is deliberately discarded. Without this
	// the published v3 extension contract — which uses `not` to forbid
	// stroke.color+stroke.gradient together and to close the path-command
	// variants — was reported as unsupported and validated NOTHING.
	if err := validate(doc, notSchema, root, path, refDepth); err == nil {
		return fmt.Errorf("%s: instance matches a schema it must not match (not)", path)
	}
	return nil
}

func validateConditionalKeywords(doc any, schema, root map[string]any, path string, refDepth int) error {
	cond, ok := schema["if"].(map[string]any)
	if !ok {
		return nil
	}
	if err := validate(doc, cond, root, path, refDepth); err == nil {
		if thenS, ok := schema["then"].(map[string]any); ok {
			return validate(doc, thenS, root, path, refDepth)
		}
		return nil
	}
	if elseS, ok := schema["else"].(map[string]any); ok {
		return validate(doc, elseS, root, path, refDepth)
	}
	return nil
}
