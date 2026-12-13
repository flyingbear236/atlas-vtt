package library

import (
	"fmt"
	"path"
	"strings"
	"unicode"
	"unicode/utf8"
)

const MaxPathBytes = 255

const MaxSegmentRunes = 120

func ValidatePath(p string) error {
	if p == "" || len(p) > MaxPathBytes || !utf8.ValidString(p) || p != path.Clean(p) || strings.HasPrefix(p, "/") || strings.ContainsRune(p, '\\') {
		return fmt.Errorf("unsafe library path %q", p)
	}
	for _, part := range strings.Split(p, "/") {
		if part == "" || part == "." || part == ".." || len([]rune(part)) > MaxSegmentRunes || strings.HasSuffix(part, " ") || strings.HasSuffix(part, ".") {
			return fmt.Errorf("unsafe library path %q", p)
		}
		if strings.ContainsAny(part, "<>:\"|?*") {
			return fmt.Errorf("unsafe library path %q", p)
		}
		for _, ch := range part {
			if unicode.IsControl(ch) {
				return fmt.Errorf("unsafe library path %q", p)
			}
		}
		base := strings.SplitN(part, ".", 2)[0]
		switch strings.ToUpper(base) {
		case "CON", "PRN", "AUX", "NUL", "COM1", "COM2", "COM3", "COM4", "COM5", "COM6", "COM7", "COM8", "COM9", "COM¹", "COM²", "COM³", "LPT1", "LPT2", "LPT3", "LPT4", "LPT5", "LPT6", "LPT7", "LPT8", "LPT9", "LPT¹", "LPT²", "LPT³":
			return fmt.Errorf("reserved Windows path %q", p)
		}
	}
	return nil
}

func ValidateFilePath(p string) error { return ValidatePath(p) }

func Key(p string) string {
	var key strings.Builder
	for _, r := range p {
		low := r
		for folded := unicode.SimpleFold(r); folded != r; folded = unicode.SimpleFold(folded) {
			if folded < low {
				low = folded
			}
		}
		key.WriteRune(low)
	}
	return key.String()
}

func HasPrefix(p, base string) bool { return p == base || strings.HasPrefix(p, base+"/") }

func RenamePath(p, old, new string) string {
	if p == old {
		return new
	}
	if strings.HasPrefix(p, old+"/") {
		return new + p[len(old):]
	}
	return p
}
