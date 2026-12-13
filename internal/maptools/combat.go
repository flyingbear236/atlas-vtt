package maptools

import (
	defs "planar/internal/definition"
)

// Movement is opt-in through the ruleset. Campaign policy defaults to own-turn,
// multiple straight segments; a GM may explicitly bypass it administratively.
type MovementPolicy struct {
	Disabled         bool `json:"disabled,omitempty"`
	AllowOutsideTurn bool `json:"allowOutsideTurn,omitempty"`
	SingleSegment    bool `json:"singleSegment,omitempty"`
}

// A token state compares a typed effective stat (current value for resources).
// Campaign entries override ruleset entries by (stat ID, rule ID).
type TokenStateRule struct {
	ID       string          `json:"id"`
	StatID   string          `json:"statId"`
	Operator string          `json:"operator,omitempty"`
	Value    *defs.StatValue `json:"value,omitempty"`
	Label    string          `json:"label,omitempty"`
	Color    string          `json:"color,omitempty"`
	Block    bool            `json:"block"`
	Priority int             `json:"priority,omitempty"`
	Disabled bool            `json:"disabled,omitempty"`
}

type CombatSettings struct {
	ActionRollMode string                        `json:"actionRollMode,omitempty"`
	TurnIndicator  string                        `json:"turnIndicator,omitempty"`
	Revision       uint64                        `json:"revision"`
	TokenStates    []TokenStateRule              `json:"tokenStates,omitempty"`
	Refills        map[string]string             `json:"refills,omitempty"`
	Costs          map[string]map[string]float64 `json:"costs,omitempty"`
}

type TokenStateKey struct{ stat, id string }

func (r TokenStateRule) Key() TokenStateKey { return TokenStateKey{r.StatID, r.ID} }
