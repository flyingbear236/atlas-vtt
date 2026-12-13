package definition

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"unicode/utf8"

	"github.com/pelletier/go-toml/v2"
)

type StatType string

const (
	StatTypeNumber  StatType = "number"
	StatTypeInteger StatType = "integer"
	StatTypeBoolean StatType = "boolean"
	StatTypeString  StatType = "string"
)

// StatValue is a tagged scalar. A missing map key remains distinguishable from
// zero, false and an empty string.
type StatValue struct {
	typ     StatType
	number  float64
	integer int64
	boolean bool
	text    string
}

func NumberStatValue(value float64) StatValue { return StatValue{typ: StatTypeNumber, number: value} }

func IntegerStatValue(value int64) StatValue { return StatValue{typ: StatTypeInteger, integer: value} }

func BooleanStatValue(value bool) StatValue { return StatValue{typ: StatTypeBoolean, boolean: value} }

func StringStatValue(value string) StatValue { return StatValue{typ: StatTypeString, text: value} }

func (v StatValue) Type() StatType { return v.typ }

func (v StatValue) Number() float64 { return v.number }

func (v StatValue) Integer() int64 { return v.integer }

func (v StatValue) Boolean() bool { return v.boolean }

func (v StatValue) String() string { return v.text }

func (v StatValue) Interface() any {
	switch v.typ {
	case StatTypeNumber:
		return v.number
	case StatTypeInteger:
		return v.integer
	case StatTypeBoolean:
		return v.boolean
	case StatTypeString:
		return v.text
	default:
		return nil
	}
}

func (v StatValue) MarshalJSON() ([]byte, error) {
	if err := ValidateStatValue(v); err != nil {
		return nil, err
	}
	return json.Marshal(struct {
		Type  StatType `json:"type"`
		Value any      `json:"value"`
	}{Type: v.Type(), Value: v.Interface()})
}

func (v *StatValue) UnmarshalJSON(data []byte) error {
	if v == nil {
		return errors.New("stat value: nil receiver")
	}
	data = bytes.TrimSpace(data)
	if len(data) > 0 && data[0] == '{' {
		var tagged struct {
			Type  StatType        `json:"type"`
			Value json.RawMessage `json:"value"`
		}
		decoder := json.NewDecoder(bytes.NewReader(data))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&tagged); err != nil || tagged.Type == "" || tagged.Value == nil || bytes.Equal(bytes.TrimSpace(tagged.Value), []byte("null")) {
			return errors.New("stat value: invalid tagged value")
		}
		var parsed StatValue
		switch tagged.Type {
		case StatTypeNumber:
			if err := json.Unmarshal(tagged.Value, &parsed.number); err != nil {
				return fmt.Errorf("stat value: number: %w", err)
			}
			parsed.typ = StatTypeNumber
		case StatTypeInteger:
			if err := json.Unmarshal(tagged.Value, &parsed.integer); err != nil {
				return fmt.Errorf("stat value: integer: %w", err)
			}
			parsed.typ = StatTypeInteger
		case StatTypeBoolean:
			if err := json.Unmarshal(tagged.Value, &parsed.boolean); err != nil {
				return fmt.Errorf("stat value: boolean: %w", err)
			}
			parsed.typ = StatTypeBoolean
		case StatTypeString:
			if err := json.Unmarshal(tagged.Value, &parsed.text); err != nil {
				return fmt.Errorf("stat value: string: %w", err)
			}
			parsed.typ = StatTypeString
		default:
			return fmt.Errorf("stat value: invalid type %q", tagged.Type)
		}
		if err := ValidateStatValue(parsed); err != nil {
			return err
		}
		*v = parsed
		return nil
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	var raw any
	if err := decoder.Decode(&raw); err != nil {
		return fmt.Errorf("stat value: %w", err)
	}
	if err := decoder.Decode(new(any)); !errors.Is(err, io.EOF) {
		return errors.New("stat value: trailing JSON")
	}
	var parsed StatValue
	switch value := raw.(type) {
	case json.Number:
		if integer, err := value.Int64(); err == nil {
			parsed = IntegerStatValue(integer)
		} else {
			number, err := value.Float64()
			if err != nil {
				return fmt.Errorf("stat value: invalid number")
			}
			if math.Trunc(number) == number {
				if math.Abs(number) > float64(MaxSafeInteger) {
					return fmt.Errorf("stat value: integer must be between %d and %d", -MaxSafeInteger, MaxSafeInteger)
				}
				parsed = IntegerStatValue(int64(number))
			} else {
				parsed = NumberStatValue(number)
			}
		}
	case bool:
		parsed = BooleanStatValue(value)
	case string:
		parsed = StringStatValue(value)
	default:
		return errors.New("stat value must be a number, integer, boolean, or string")
	}
	if err := ValidateStatValue(parsed); err != nil {
		return err
	}
	*v = parsed
	return nil
}

type StatKind string

const StatKindResource StatKind = "resource"

type StatDefinition struct {
	Movement  bool           `json:"movement,omitempty"`
	Budget    bool           `json:"budget,omitempty"`
	Refill    string         `json:"refill,omitempty"`
	CostScope string         `json:"costScope,omitempty"`
	ID        string         `json:"id"`
	Name      string         `json:"name"`
	Type      StatType       `json:"type"`
	Kind      StatKind       `json:"kind,omitempty"`
	Group     string         `json:"group,omitempty"`
	Default   *StatValue     `json:"default,omitempty"`
	V04       *RulesetFields `json:"v04,omitempty"`
}

func (definition StatDefinition) IsResource() bool { return definition.Kind == StatKindResource }

// ResolveAddedStatValue applies a default only for the explicit "add stat"
// operation. EffectiveCharacterState deliberately never calls it.
func ResolveAddedStatValue(definition StatDefinition, value *StatValue) (StatValue, error) {
	if value == nil {
		if definition.Default == nil {
			return StatValue{}, fmt.Errorf("stat %q has no value or default", definition.ID)
		}
		value = definition.Default
	}
	if err := ValidateStatValueForDefinition(definition, *value); err != nil {
		return StatValue{}, err
	}
	return *value, nil
}

func ValidateStatDefinition(definition StatDefinition) error {
	if definition.V04 != nil {
		// The snapshot validates v0.4 declarations with their source and references.
		return nil
	}
	if err := ValidateID(definition.ID); err != nil {
		return fmt.Errorf("stat id: %w", err)
	}
	if err := ValidateText("stat name", definition.Name, MaxDefinitionNameRunes, true); err != nil {
		return err
	}
	if err := ValidateText("stat group", definition.Group, MaxDefinitionNameRunes, true); err != nil {
		return err
	}
	switch definition.Type {
	case StatTypeNumber, StatTypeInteger, StatTypeBoolean, StatTypeString:
	default:
		return fmt.Errorf("stat %q has invalid type %q", definition.ID, definition.Type)
	}
	switch definition.Kind {
	case "", StatKindResource:
	default:
		return fmt.Errorf("stat %q has invalid kind %q", definition.ID, definition.Kind)
	}
	if definition.Default != nil {
		if err := ValidateStatValueForDefinition(definition, *definition.Default); err != nil {
			return fmt.Errorf("stat %q default: %w", definition.ID, err)
		}
	}
	return nil
}

func ValidateStatValue(value StatValue) error {
	switch value.typ {
	case StatTypeNumber:
		if math.IsNaN(value.number) || math.IsInf(value.number, 0) {
			return errors.New("number stat must be finite")
		}
	case StatTypeInteger:
		if value.integer < -MaxSafeInteger || value.integer > MaxSafeInteger {
			return fmt.Errorf("integer stat must be between %d and %d", -MaxSafeInteger, MaxSafeInteger)
		}
	case StatTypeBoolean:
	case StatTypeString:
		if !utf8.ValidString(value.text) || utf8.RuneCountInString(value.text) > MaxStatStringRunes {
			return errors.New("string stat exceeds domain limits")
		}
	default:
		return fmt.Errorf("invalid stat value type %q", value.typ)
	}
	return nil
}

func ValidateStatValueForDefinition(definition StatDefinition, value StatValue) error {
	if err := ValidateStatValue(value); err != nil {
		return fmt.Errorf("stat %q: %w", definition.ID, err)
	}
	if value.Type() != definition.Type {
		if definition.Type == "" && definition.V04 != nil && definition.Default == nil && value.Type() != StatTypeNumber {
			return nil // A dynamically typed formula is checked against its evaluated base.
		}
		return fmt.Errorf("stat %q requires %q, got %q", definition.ID, definition.Type, value.Type())
	}
	return nil
}

func CloneStatDefinition(definition StatDefinition) StatDefinition {
	if definition.Default != nil {
		value := *definition.Default
		definition.Default = &value
	}
	return definition
}

func CloneStatValues(values map[string]StatValue) map[string]StatValue {
	result := make(map[string]StatValue, len(values))
	for id, value := range values {
		result[id] = value
	}
	return result
}

// RulesetFields is immutable. TOML encoding in persisted JSON preserves types
// that JSON cannot distinguish, including integers, dates and non-finite floats.
type RulesetFields struct {
	values map[string]any
	toml   string
}

// Values returns the decoded fields for read-only use.
func (f *RulesetFields) Values() map[string]any { return f.values }

// TOML returns the source with its original value types.
func (f *RulesetFields) TOML() string { return f.toml }

func NewRulesetFields(values map[string]any) (*RulesetFields, error) {
	var out bytes.Buffer
	if err := toml.NewEncoder(&out).SetTablesInline(true).Encode(values); err != nil {
		return nil, err
	}
	return &RulesetFields{values: values, toml: out.String()}, nil
}

func (f RulesetFields) MarshalJSON() ([]byte, error) { return json.Marshal(f.toml) }

func (f *RulesetFields) UnmarshalJSON(data []byte) error {
	var source string
	if err := json.Unmarshal(data, &source); err != nil {
		return err
	}
	values := map[string]any{}
	if err := toml.Unmarshal([]byte(source), &values); err != nil {
		return err
	}
	canonical, err := NewRulesetFields(values)
	if err == nil {
		*f = *canonical
	}
	return err
}
