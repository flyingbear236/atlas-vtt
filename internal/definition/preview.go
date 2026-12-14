package definition

import (
	"fmt"
	"math"
	"regexp"
	"strings"
	"unicode/utf8"
)

var previewVariable = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]{0,31}$`)

func ValidateEffectPreview(f map[string]any) error {
	vars, ok := f["preview_vars"].(map[string]any)
	if f["preview_vars"] != nil && (!ok || len(vars) > 16) {
		return fmt.Errorf("preview_vars must be a table with up to 16 literals")
	}
	for key, raw := range vars {
		valid := false
		switch v := raw.(type) {
		case int64, bool:
			valid = true
		case float64:
			valid = !math.IsNaN(v) && !math.IsInf(v, 0)
		case string:
			valid = ValidateText(key, v, 48, false) == nil
		}
		if !valid || key == "duration" || !previewVariable.MatchString(key) {
			return fmt.Errorf("invalid preview_vars.%s", key)
		}
	}
	if raw, exists := f["preview_text"]; exists {
		text, _ := raw.(string)
		_, err := formatPreview(text, vars, nil, true)
		return err
	}
	return nil
}

func ValidateCrossingPreview(text string, def *RulesetFields, check bool) error {
	var vars map[string]any
	if def != nil {
		vars, _ = def.Values()["preview_vars"].(map[string]any)
	}
	_, err := formatPreview(text, vars, nil, check)
	return err
}

// Only explicit literals and the crossing lifetime are visible. Never inspect
// source bindings, run formulas or interpret values as templates.
func PreviewText(text string, fields map[string]any, duration *int64) string {
	if !strings.ContainsAny(text, "{}") {
		return text
	}
	vars, _ := fields["preview_vars"].(map[string]any)
	result, err := formatPreview(text, vars, duration, true)
	if err != nil {
		return "?"
	}
	return result
}

func formatPreview(text string, vars map[string]any, duration *int64, check bool) (string, error) {
	if err := ValidateText("preview_text", text, 180, false); err != nil {
		return "", err
	}
	var out strings.Builder
	for {
		before, rest, found := strings.Cut(text, "{")
		if strings.Contains(before, "}") {
			return "", fmt.Errorf("unmatched } in preview_text")
		}
		out.WriteString(before)
		if !found {
			break
		}
		key, tail, ok := strings.Cut(rest, "}")
		if !ok || !previewVariable.MatchString(key) {
			return "", fmt.Errorf("invalid preview_text variable")
		}
		if key == "duration" {
			if duration != nil {
				fmt.Fprint(&out, *duration)
			} else {
				out.WriteString("?")
			}
		} else if value, exists := vars[key]; exists {
			fmt.Fprint(&out, value)
		} else if check {
			return "", fmt.Errorf("unknown preview_text variable %q", key)
		}
		text = tail
	}
	if utf8.RuneCountInString(out.String()) > 240 {
		return "", fmt.Errorf("preview_text is too long")
	}
	return out.String(), nil
}
