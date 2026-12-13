package dice

import (
	cryptorand "crypto/rand"
	"errors"
	"fmt"
	"math"
	"math/big"
	"time"

	defs "planar/internal/definition"
)

func ValidSides(sides int) bool {
	switch sides {
	case 4, 6, 8, 10, 12, 20:
		return true
	default:
		return false
	}
}

// RollRequest contains both request fields and server-owned fields which an
// untrusted transport might try to supply. Execute rejects every server-owned
// field instead of silently ignoring it.
type RollRequest struct {
	Count               *int        `json:"count,omitempty"`
	Sides               *int        `json:"sides,omitempty"`
	Groups              []DiceGroup `json:"groups,omitempty"`
	ManualModifier      *float64    `json:"manualModifier,omitempty"`
	CharacterInstanceID string      `json:"characterInstanceId,omitempty"`
	ActionID            string      `json:"actionId,omitempty"`
	RollSpecID          string      `json:"rollSpecId,omitempty"`

	ID            string     `json:"id,omitempty"`
	UserID        string     `json:"userId,omitempty"`
	AuthorName    string     `json:"authorName,omitempty"`
	CharacterName string     `json:"characterName,omitempty"`
	ActionName    string     `json:"actionName,omitempty"`
	RollSpecName  string     `json:"rollSpecName,omitempty"`
	Results       []int      `json:"results,omitempty"`
	Modifier      *float64   `json:"modifier,omitempty"`
	Total         *float64   `json:"total,omitempty"`
	Timestamp     *time.Time `json:"timestamp,omitempty"`
}

type DiceGroup struct {
	Count   int   `json:"count"`
	Sides   int   `json:"sides"`
	Results []int `json:"results,omitempty"`
}

type RollEvent struct {
	ID                  string      `json:"id"`
	SceneID             string      `json:"sceneId"`
	UserID              string      `json:"userId"`
	AuthorName          string      `json:"authorName"`
	CharacterInstanceID string      `json:"characterInstanceId,omitempty"`
	CharacterName       string      `json:"characterName,omitempty"`
	Count               int         `json:"count"`
	Sides               int         `json:"sides"`
	Results             []int       `json:"results"`
	Groups              []DiceGroup `json:"groups,omitempty"`
	Modifier            float64     `json:"modifier"`
	Total               float64     `json:"total"`
	Timestamp           time.Time   `json:"timestamp"`
}

// DiceRNG returns a uniformly selected value in [0, upperBound). Keeping the
// small interface independent from RollService makes deterministic and error
// paths cheap to test.
type DiceRNG interface {
	Intn(upperBound int) (int, error)
}

type CryptoDiceRNG struct{}

func (CryptoDiceRNG) Intn(upperBound int) (int, error) {
	if upperBound <= 0 {
		return 0, errors.New("dice RNG upper bound must be positive")
	}
	value, err := cryptorand.Int(cryptorand.Reader, big.NewInt(int64(upperBound)))
	if err != nil {
		return 0, err
	}
	return int(value.Int64()), nil
}

func ValidateParameters(count, sides int) error {
	if count < 1 || count > defs.MaxDicePerRoll {
		return fmt.Errorf("dice count must be between 1 and %d", defs.MaxDicePerRoll)
	}
	if !ValidSides(sides) {
		return fmt.Errorf("unsupported die with %d sides", sides)
	}
	return nil
}

func ValidateGroups(groups []DiceGroup) error {
	if len(groups) == 0 || len(groups) > 16 {
		return errors.New("dice roll must contain between 1 and 16 groups")
	}
	total := 0
	for _, group := range groups {
		if err := ValidateParameters(group.Count, group.Sides); err != nil {
			return err
		}
		total += group.Count
		if total > defs.MaxDicePerRoll {
			return fmt.Errorf("total dice count must not exceed %d", defs.MaxDicePerRoll)
		}
	}
	return nil
}

func ValidateRollNumber(name string, value float64) error {
	if math.IsNaN(value) || math.IsInf(value, 0) || math.Abs(value) > float64(defs.MaxSafeInteger) {
		return fmt.Errorf("%s is outside the finite precisely representable range", name)
	}
	return nil
}
