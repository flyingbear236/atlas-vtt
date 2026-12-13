package tomledit

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"

	"github.com/pelletier/go-toml/v2"
)

func ParsePresetTableHeader(line string) ([]string, bool, bool) {
	raw := strings.TrimSpace(line)
	if !strings.HasPrefix(raw, "[") {
		return nil, false, false
	}
	// Parse the header with the actual TOML parser, including quoted/dotted keys.
	// Comments after the header are allowed. Non-header text is rejected.
	var parsed map[string]any
	if err := toml.Unmarshal([]byte(raw+"\n__atlas_header_marker__ = true\n"), &parsed); err != nil {
		return nil, false, false
	}
	var result []string
	cursor := parsed
	for len(cursor) == 1 {
		for key, value := range cursor {
			result = append(result, key)
			switch child := value.(type) {
			case map[string]any:
				cursor = child
			case []any:
				if len(child) != 1 {
					return nil, false, false
				}
				next, ok := child[0].(map[string]any)
				if !ok {
					return nil, false, false
				}
				cursor = next
			default:
				if key == "__atlas_header_marker__" {
					return result[:len(result)-1], strings.HasPrefix(raw, "[["), true
				}
				return nil, false, false
			}
		}
	}
	return nil, false, false
}

// sourceTOMLTable represents a table and its unmodified source lines. This is
// intentionally not a formatter: only changed value spans are rewritten.
type Table struct {
	Key, header string
	array       bool
	Lines       []string
}

func Tables(source string) ([]Table, error) {
	// When a changed document contains multiline strings, header-looking text
	// can be data. Reject the edit instead of risking corruption.
	if strings.Contains(source, `"""`) || strings.Contains(source, `'''`) {
		return nil, fmt.Errorf("multiline TOML strings cannot be safely rewritten")
	}
	tables := []Table{{Key: "", header: ""}}
	for _, line := range strings.SplitAfter(source, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "[") && !strings.HasPrefix(trimmed, "#") {
			parts, array, ok := ParsePresetTableHeader(line)
			if !ok {
				return nil, fmt.Errorf("ambiguous TOML header %q", trimmed)
			}
			key := strings.Join(parts, "\x00")
			if array && len(parts) == 3 && parts[0] == "actions" && parts[2] == "rolls" {
				// Roll IDs, not array positions, determine stable ownership.
				key += "\x00@roll"
			} else if array && len(parts) == 1 && parts[0] == "stats" {
				key += "\x00@stat"
			} else if array {
				return nil, fmt.Errorf("unsupported TOML array table %q", trimmed)
			}
			tables = append(tables, Table{Key: key, header: line, array: array, Lines: []string{line}})
			continue
		}
		tables[len(tables)-1].Lines = append(tables[len(tables)-1].Lines, line)
	}
	for i := range tables {
		table := &tables[i]
		if strings.HasSuffix(table.Key, "\x00@roll") || table.Key == "stats\x00@stat" {
			id, ok := sourceTableValue(*table, "id")
			if !ok {
				return nil, fmt.Errorf("array table has no id")
			}
			var decoded map[string]string
			if err := toml.Unmarshal([]byte("id = "+id), &decoded); err != nil {
				return nil, fmt.Errorf("invalid array table id: %w", err)
			}
			if table.Key == "stats\x00@stat" {
				table.Key = "stats\x00" + decoded["id"]
			} else {
				table.Key = strings.TrimSuffix(table.Key, "\x00@roll") + "\x00" + decoded["id"]
			}
		}
	}
	return tables, nil
}

// sourceValueRange parses one single-line key/value pair, ignoring strings and
// inline comments. It returns the exact value span (without spaces or comment).
func ValueRange(line string) (string, int, int, bool) {
	quoted, escaped := byte(0), false
	eq := -1
	for i := 0; i < len(line); i++ {
		c := line[i]
		if quoted != 0 {
			if escaped {
				escaped = false
				continue
			}
			if c == '\\' && quoted == '"' {
				escaped = true
				continue
			}
			if c == quoted {
				quoted = 0
			}
		} else {
			if c == '"' || c == '\'' {
				quoted = c
			} else if c == '#' {
				return "", 0, 0, false
			} else if c == '=' {
				eq = i
				break
			}
		}
	}
	if eq < 0 {
		return "", 0, 0, false
	}
	rawKey := strings.TrimSpace(line[:eq])
	var keyData map[string]any
	if err := toml.Unmarshal([]byte(rawKey+" = 0"), &keyData); err != nil {
		return "", 0, 0, false
	}
	key := rawKey
	if len(keyData) == 1 {
		for k := range keyData {
			key = k
		}
	}
	begin := eq + 1
	for begin < len(line) && (line[begin] == ' ' || line[begin] == '\t') {
		begin++
	}
	quoted, escaped = 0, false
	level := 0
	end := len(line)
	for i := begin; i < len(line); i++ {
		c := line[i]
		if quoted != 0 {
			if escaped {
				escaped = false
				continue
			}
			if c == '\\' && quoted == '"' {
				escaped = true
				continue
			}
			if c == quoted {
				quoted = 0
			}
		} else {
			switch c {
			case '\'', '"':
				quoted = c
			case '[', '{':
				level++
			case ']', '}':
				level--
			case '#':
				if level == 0 {
					end = i
					i = len(line)
				}
			case '\r', '\n':
				if level == 0 {
					end = i
					i = len(line)
				}
			}
		}
	}
	if quoted != 0 || level != 0 {
		return "", 0, 0, false
	}
	for end > begin && (line[end-1] == ' ' || line[end-1] == '\t' || line[end-1] == '\r' || line[end-1] == '\n') {
		end--
	}
	return key, begin, end, end > begin
}

func sourceTableValue(table Table, key string) (string, bool) {
	for _, line := range table.Lines {
		k, a, b, ok := ValueRange(line)
		if ok && k == key {
			return line[a:b], true
		}
	}
	return "", false
}

func sourceValueEqual(a, b string) bool {
	var x, y map[string]any
	if toml.Unmarshal([]byte("v = "+a), &x) != nil || toml.Unmarshal([]byte("v = "+b), &y) != nil {
		return a == b
	}
	return reflect.DeepEqual(x, y)
}

func sourceValueStyle(original, next string) string {
	// A literal string stays literal where the new value can be represented.
	if strings.HasPrefix(original, "'") && strings.HasSuffix(original, "'") && strings.HasPrefix(next, "\"") && strings.HasSuffix(next, "\"") {
		var data map[string]string
		if toml.Unmarshal([]byte("v = "+next), &data) == nil && !strings.Contains(data["v"], "'") && !strings.ContainsAny(data["v"], "\n\r") {
			return "'" + data["v"] + "'"
		}
	}
	// Likewise, preserve a basic string when canonical encoding selected a
	// literal string. JSON string encoding is valid TOML basic-string syntax.
	if strings.HasPrefix(original, "\"") && strings.HasSuffix(original, "\"") && strings.HasPrefix(next, "'") && strings.HasSuffix(next, "'") {
		var data map[string]string
		if toml.Unmarshal([]byte("v = "+next), &data) == nil {
			if encoded, err := json.Marshal(data["v"]); err == nil {
				return string(encoded)
			}
		}
	}
	return next
}

func RewriteTable(old, want Table) (string, error) {
	desired := map[string]string{}
	order := []string{}
	for _, line := range want.Lines {
		key, a, b, ok := ValueRange(line)
		if ok {
			if _, exists := desired[key]; exists {
				return "", fmt.Errorf("duplicate key %q", key)
			}
			desired[key] = line[a:b]
			order = append(order, key)
		}
	}
	result := make([]string, 0, len(old.Lines)+len(order))
	start := 0
	if old.header != "" {
		result = append(result, old.header)
		start = 1
	}
	seen := map[string]bool{}
	for _, line := range old.Lines[start:] {
		key, a, b, ok := ValueRange(line)
		if !ok {
			result = append(result, line)
			continue
		}
		if seen[key] {
			return "", fmt.Errorf("duplicate key %q", key)
		}
		seen[key] = true
		next, exists := desired[key]
		if !exists {
			if (key == "kind" || key == "group" || key == "description" || key == "tags" || key == "modifier_fixed" || key == "modifier_stat" || key == "artwork" || key == "avatar") && (sourceValueEqual(line[a:b], `""`) || sourceValueEqual(line[a:b], `0`) || sourceValueEqual(line[a:b], `[]`) || sourceValueEqual(line[a:b], `false`)) {
				result = append(result, line)
				continue
			}
			if old.Key == "" || (strings.HasPrefix(old.Key, "stats\x00") && old.array && key == "id") {
				result = append(result, line)
			}
			continue
		}
		if sourceValueEqual(line[a:b], next) {
			result = append(result, line)
		} else {
			result = append(result, line[:a]+sourceValueStyle(line[a:b], next)+line[b:])
		}
	}
	newline := "\n"
	for _, line := range old.Lines {
		if strings.HasSuffix(line, "\r\n") {
			newline = "\r\n"
			break
		}
	}
	// Insert new assignments before trailing comments for the next definition.
	pos := len(result)
	for pos > start {
		t := strings.TrimSpace(result[pos-1])
		if t != "" && !strings.HasPrefix(t, "#") {
			break
		}
		pos--
	}
	if pos > 0 && !strings.HasSuffix(result[pos-1], "\n") {
		result[pos-1] += newline
	}
	for _, key := range order {
		if !seen[key] {
			result = append(result[:pos], append([]string{key + " = " + desired[key] + newline}, result[pos:]...)...)
			pos++
		}
	}
	return strings.Join(result, ""), nil
}
