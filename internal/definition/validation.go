package definition

import (
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Character-domain limits are kept together so import, commands and UI can use
// the same contract in later stages.
const (
	DefaultCharacterName                = "Новый персонаж"
	MaxDefinitionIDRunes                = 128
	MaxDefinitionNameRunes              = 200
	MaxDefinitionDescriptionRunes       = 2000
	MaxStatStringRunes                  = 4000
	MaxStatsPerRegistry                 = 256
	MaxActionsPerRegistry               = 256
	MaxPresetsPerRegistry               = 256
	MaxStatsPerCharacter                = 128
	MaxActionsPerCharacter              = 128
	MaxCharacterInstances               = 100000
	MaxRollSpecsPerAction               = 16
	MaxTagsPerAction                    = 32
	MaxDefinitionDocumentBytes          = 1 << 20
	MaxDicePerRoll                      = 100
	MaxSafeInteger                int64 = 1<<53 - 1
)

func ValidateID(id string) error {
	if id == "" || !utf8.ValidString(id) || strings.TrimSpace(id) != id || utf8.RuneCountInString(id) > MaxDefinitionIDRunes {
		return errors.New("must be non-empty valid Unicode without surrounding whitespace and within the length limit")
	}
	for _, r := range id {
		if unicode.IsControl(r) || r == '\u0000' {
			return errors.New("must not contain control characters")
		}
	}
	return nil
}

func ValidateText(field, value string, maxRunes int, emptyAllowed bool) error {
	if !utf8.ValidString(value) || utf8.RuneCountInString(value) > maxRunes || (!emptyAllowed && strings.TrimSpace(value) == "") {
		return fmt.Errorf("%s is invalid or exceeds its length limit", field)
	}
	return nil
}

func SortedIDs[T any](values map[string]T) []string {
	ids := make([]string, 0, len(values))
	for id := range values {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

func CheckStepFields(table map[string]any, allowed string) error {
	fields := strings.Fields(allowed)
	for _, key := range SortedIDs(table) {
		if !slices.Contains(fields, key) {
			return fmt.Errorf("unexpected field %q", key)
		}
	}
	return nil
}

const (
	MaxExpressionBytes = 4096
	MaxExpressionNodes = 256
	MaxExpressionDepth = 48
	MaxExpressionSteps = 4096
	MaxExpressionSides = 10000
	MaxRationalBits    = 128
)
