package main

import (
	"fmt"
	"reflect"
	"slices"
	"sort"
	"strings"

	"github.com/pelletier/go-toml/v2"
	"github.com/pelletier/go-toml/v2/unstable"
)

func rewriteObjectSource(source string, doc rulesetV04Document, id string, next *RulesetFields) (string, error) {
	original := doc["object"][id]
	doc["object"][id] = next
	changes := map[string]any{}
	for key, value := range next.values {
		before := original.values[key]
		if !slices.Contains(rulesetReservedFields["object"], key) && !editableObjectProperty(key, before) {
			continue
		}
		if reflect.DeepEqual(before, value) {
			continue
		}
		changes[key] = value
	}
	for key := range original.values {
		if _, exists := next.values[key]; !exists {
			changes[key] = nil
		}
	}
	patched, err := patchObjectTable(source, id, changes)
	if err != nil {
		return "", err
	}
	parsed, _, err := rulesetV04Source([]byte(patched))
	if err != nil || !equalRulesetV04Documents(parsed, doc) {
		return "", fmt.Errorf("cannot safely update source for object %q", id)
	}
	return patched, nil
}

type objectSourceEdit struct {
	start, end int
	text       string
}

func hasTOMLPathPrefix(path, prefix []string) bool {
	return len(path) >= len(prefix) && slices.Equal(path[:len(prefix)], prefix)
}

func objectTOMLValue(value any) (string, error) {
	encoded, err := newRulesetFields(map[string]any{"v": value})
	if err != nil {
		return "", err
	}
	_, raw, _ := strings.Cut(encoded.toml, "=")
	return strings.TrimSpace(raw), nil
}

func patchObjectTable(source, id string, changes map[string]any) (string, error) {
	parts, err := parseRulesetPath("object." + id)
	if err != nil {
		return "", err
	}
	var parser unstable.Parser
	parser.Reset([]byte(source))
	var table []string
	var edits []objectSourceEdit
	insertAt, prefix, header := -1, "", false
	lineEnd := func(offset int) int {
		if i := strings.IndexByte(source[offset:], '\n'); i >= 0 {
			return offset + i + 1
		}
		return len(source)
	}
	for parser.NextExpression() {
		expr := parser.Expression()
		if expr.Kind == unstable.Table || expr.Kind == unstable.ArrayTable {
			table = rulesetTOMLKey(expr)
			if expr.Kind == unstable.Table && slices.Equal(table, parts) {
				keys := expr.Key()
				keys.Next()
				insertAt, prefix, header = lineEnd(int(keys.Node().Raw.Offset)), "", true
			}
			continue
		}
		if expr.Kind != unstable.KeyValue || !hasTOMLPathPrefix(parts, table) {
			continue
		}
		path := slices.Concat(table, rulesetTOMLKey(expr))
		start, end := int(expr.Raw.Offset), int(expr.Raw.Offset+expr.Raw.Length)
		if hasTOMLPathPrefix(path, parts) && len(path) > len(parts) {
			if !header && insertAt == -1 {
				insertAt = lineEnd(end)
				prefix = rulesetPath(parts[len(table):]) + "."
			}
			if len(path) != len(parts)+1 {
				continue
			}
			key := path[len(parts)]
			value, changed := changes[key]
			if changed {
				var raw string
				if value != nil {
					start = objectValueStart(source, expr, end)
					raw, err = objectTOMLValue(value)
					if err != nil {
						return "", err
					}
				}
				edits = append(edits, objectSourceEdit{start, end, raw})
				delete(changes, key)
			}
		} else if hasTOMLPathPrefix(parts, path) && expr.Value().Kind == unstable.InlineTable {
			start = objectValueStart(source, expr, end)
			raw, err := patchInlineObject(source[start:end], parts[len(path):], changes)
			if err != nil {
				return "", err
			}
			edits = append(edits, objectSourceEdit{start, end, raw})
			clear(changes)
		}
	}
	if err := parser.Error(); err != nil {
		return "", err
	}
	if len(changes) > 0 {
		var added strings.Builder
		if insertAt == -1 {
			insertAt = len(source)
			fmt.Fprintf(&added, "\n[%s]\n", rulesetPath(parts))
		} else if insertAt > 0 && source[insertAt-1] != '\n' {
			added.WriteByte('\n')
		}
		newline := "\n"
		if insertAt >= 2 && source[insertAt-2:insertAt] == "\r\n" {
			newline = "\r\n"
		}
		for _, key := range sortedDefinitionIDs(changes) {
			if value := changes[key]; value != nil {
				raw, err := objectTOMLValue(value)
				if err != nil {
					return "", err
				}
				fmt.Fprintf(&added, "%s%s = %s%s", prefix, key, raw, newline)
			}
		}
		edits = append(edits, objectSourceEdit{insertAt, insertAt, added.String()})
	}
	sort.SliceStable(edits, func(i, j int) bool {
		if edits[i].start == edits[j].start {
			return edits[i].end < edits[j].end
		}
		return edits[i].start < edits[j].start
	})
	var out strings.Builder
	cursor := 0
	for _, edit := range edits {
		out.WriteString(source[cursor:edit.start])
		out.WriteString(edit.text)
		cursor = edit.end
	}
	out.WriteString(source[cursor:])
	return out.String(), nil
}

func objectValueStart(source string, expr *unstable.Node, end int) int {
	var keyEnd int
	for keys := expr.Key(); keys.Next(); {
		raw := keys.Node().Raw
		keyEnd = int(raw.Offset + raw.Length)
	}
	start := keyEnd + strings.IndexByte(source[keyEnd:end], '=') + 1
	for source[start] == ' ' || source[start] == '\t' {
		start++
	}
	return start
}

func patchInlineObject(raw string, suffix []string, changes map[string]any) (string, error) {
	var wrapper map[string]map[string]any
	if err := toml.Unmarshal([]byte("v = "+raw), &wrapper); err != nil {
		return "", err
	}
	fields := wrapper["v"]
	for _, part := range suffix {
		fields, _ = fields[part].(map[string]any)
		if fields == nil {
			return "", fmt.Errorf("inline object source missing path %q", part)
		}
	}
	for key, value := range changes {
		if value == nil {
			delete(fields, key)
		} else {
			fields[key] = value
		}
	}
	return objectTOMLValue(wrapper["v"])
}
