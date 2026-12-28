package server

import (
	"fmt"
	"slices"

	defs "planar/internal/definition"
	"planar/internal/rulesource"
)

type rulesetEventView struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Scope string `json:"scope"`
}

func readRulesetEvent(id string, fields *defs.RulesetFields) (rulesetEventView, error) {
	f := fields.Values()
	name, err := rulesource.String(f, "name", true)
	if err != nil {
		return rulesetEventView{}, err
	}
	if err := defs.ValidateText("event name", name, 80, false); err != nil {
		return rulesetEventView{}, err
	}
	if err := defs.CheckStepFields(f, "name scope"); err != nil {
		return rulesetEventView{}, err
	}
	scope, _ := f["scope"].(string)
	if scope != "campaign" && scope != "scene" {
		return rulesetEventView{}, fmt.Errorf("event.scope must be campaign or scene")
	}
	return rulesetEventView{ID: id, Name: name, Scope: scope}, nil
}

type effectBoundary struct {
	At        string `json:"at" toml:"at"`
	Scene     string `json:"scene,omitempty" toml:"scene,omitempty"`
	Character string `json:"character,omitempty" toml:"character,omitempty"`
	Event     string `json:"event,omitempty" toml:"event,omitempty"`
}

type effectDeadline struct {
	Key      effectBoundary `json:"key" toml:"key"`
	Of       string         `json:"of,omitempty" toml:"of,omitempty"`
	SkipTurn string         `json:"skipTurn,omitempty" toml:"skip_turn,omitempty"`
}

// Describe the timing without exposing the source's identity, the scene ID or
// the GM's private event name.
func (d effectDeadline) label() string {
	who := " получателя"
	if d.Of == "source" {
		who = " источника"
	}
	switch d.Key.At {
	case "turn_start":
		return "В начале хода" + who
	case "turn_end":
		return "В конце хода" + who
	case "round_start":
		return "В начале раунда"
	case "round_end":
		return "В конце раунда"
	case "event":
		return "При объявлении события ведущим"
	}
	return ""
}

type effectDeadlinePlan struct {
	at, of, event string
	skipCurrent   bool
}

func parseEffectDeadline(raw any) (*effectDeadlinePlan, error) {
	f, ok := raw.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("grant.expires requires a table")
	}
	if err := defs.CheckStepFields(f, "at of event skip_current"); err != nil {
		return nil, err
	}
	d := &effectDeadlinePlan{}
	d.at, _ = f["at"].(string)
	d.of, _ = f["of"].(string)
	d.event, _ = f["event"].(string)
	d.skipCurrent, _ = f["skip_current"].(bool)
	switch d.at {
	case "turn_start", "turn_end":
		if (d.of == "source" || d.of == "recipient") && f["event"] == nil &&
			(f["skip_current"] == nil || d.at == "turn_end" && d.skipCurrent) {
			return d, nil
		}
	case "round_start", "round_end":
		if f["of"] == nil && f["event"] == nil && f["skip_current"] == nil {
			return d, nil
		}
	case "event":
		if defs.ValidateID(d.event) == nil && f["of"] == nil && f["skip_current"] == nil {
			return d, nil
		}
	}
	return nil, fmt.Errorf("invalid grant.expires boundary, address or event")
}

func (d effectDeadline) valid(e TimedEffect, events map[string]*defs.RulesetFields) bool {
	if e.Permanent || e.OriginAreaID != "" || e.AreaID != "" || e.RemainingMS != -1 || e.ProgressMS != 0 {
		return false
	}
	k := d.Key
	switch k.At {
	case "turn_start", "turn_end":
		return k.validCombatAddress(d.Of, e) &&
			(d.SkipTurn == "" || k.At == "turn_end" && defs.ValidateID(d.SkipTurn) == nil)
	case "round_start", "round_end":
		return k.validCombatAddress(d.Of, e) && d.SkipTurn == ""
	case "event":
		fields := events[k.Event]
		if fields == nil || k.Character != "" || d.Of != "" || d.SkipTurn != "" {
			return false
		}
		scope := fields.Values()["scope"]
		return scope == "campaign" && k.Scene == "" || scope == "scene" && defs.ValidateID(k.Scene) == nil
	}
	return false
}

func (k effectBoundary) validCombatAddress(of string, e TimedEffect) bool {
	if defs.ValidateID(k.Scene) != nil || k.Event != "" {
		return false
	}
	switch k.At {
	case "turn_start", "turn_end":
		return of == "source" && k.Character == e.Source.CharacterID ||
			of == "recipient" && k.Character == e.Recipient
	case "round_start", "round_end":
		return k.Character == "" && of == ""
	}
	return false
}

func (p effectDeadlinePlan) bind(ss *Session, sceneID string, source, recipient string) (*effectDeadline, error) {
	key := effectBoundary{At: p.at, Scene: sceneID, Event: p.event}
	switch p.of {
	case "source":
		key.Character = source
	case "recipient":
		key.Character = recipient
	}
	if p.at == "event" && ss.Ruleset.Events[p.event].Values()["scope"] == "campaign" {
		key.Scene = ""
	} else if ss.Scenes[sceneID] == nil {
		return nil, fmt.Errorf("Для срока эффекта нужна игровая сцена")
	}
	d := &effectDeadline{Key: key, Of: p.of}
	if p.skipCurrent && ss.CombatSceneID == sceneID {
		scene := ss.Scenes[sceneID]
		if scene.Tokens[scene.Initiative.Active].CharacterInstanceID == key.Character {
			d.SkipTurn = scene.Initiative.TurnID
		}
	}
	return d, nil
}

// Derived solely from saved grants. Only subscribed recipients are visited
// at a boundary, and clocks never wake for these grants.
func (ss *Session) indexEffectBoundaries(recipient string) {
	for _, key := range ss.effectBoundaryKeys[recipient] {
		delete(ss.effectBoundaries[key], recipient)
		if len(ss.effectBoundaries[key]) == 0 {
			delete(ss.effectBoundaries, key)
		}
	}
	delete(ss.effectBoundaryKeys, recipient)
	add := func(key effectBoundary) {
		if ss.effectBoundaries == nil {
			ss.effectBoundaries = map[effectBoundary]map[string]bool{}
			ss.effectBoundaryKeys = map[string][]effectBoundary{}
		}
		if ss.effectBoundaries[key] == nil {
			ss.effectBoundaries[key] = map[string]bool{}
		}
		if !ss.effectBoundaries[key][recipient] {
			ss.effectBoundaries[key][recipient] = true
			ss.effectBoundaryKeys[recipient] = append(ss.effectBoundaryKeys[recipient], key)
		}
	}
	for _, e := range ss.CharacterInstances[recipient].TimedEffects {
		if e.Paused {
			continue
		}
		if e.Deadline != nil {
			add(e.Deadline.Key)
		}
		if e.Clock != nil {
			add(e.Clock.Key)
		}
	}
}

func (b *effectClockBatch) deliverEffectBoundary(key effectBoundary, turnID string, interval int64) error {
	if key.At != "event" && b.ss.EffectTimeDisabled {
		return nil
	}
	for _, cid := range defs.SortedIDs(b.ss.effectBoundaries[key]) {
		if interval > 0 {
			if err := b.advanceEffectClock(cid, b.clockTime, interval, true, false, false, key.At == "turn_start", &key); err != nil {
				return err
			}
		}
		old := b.ss.CharacterInstances[cid]
		due := func(e TimedEffect) bool {
			return !e.Paused && e.Deadline != nil && e.Deadline.Key == key &&
				(e.Deadline.SkipTurn == "" || e.Deadline.SkipTurn != turnID)
		}
		next := filterTimedEffects(old, due)
		if len(next.TimedEffects) == len(old.TimedEffects) {
			continue
		}
		reg, err := b.areaRegistry()
		if err != nil {
			return err
		}
		next, _, err = preserveResourceCurrents(old, reg, next, reg, "")
		if err == nil {
			next, err = b.reconcileClockSource(next)
		}
		if err != nil {
			// A later edit can make expiry invalid. Isolate that grant
			// as the personal clock does and keep the turn available.
			paused := old
			paused.TimedEffects = slices.Clone(old.TimedEffects)
			for i, effect := range paused.TimedEffects {
				if due(effect) {
					paused.TimedEffects[i].Paused = true
				}
			}
			b.stage(paused)
			continue
		}
		b.stage(next)
		b.markMechanical(cid)
	}
	return nil
}

func (b *effectClockBatch) announceEvent(scene *Scene, id string) error {
	fields := b.ss.Ruleset.Events[id]
	if fields == nil {
		return fmt.Errorf("Событие больше не определено в рулсете")
	}
	key := effectBoundary{At: "event", Event: id}
	if fields.Values()["scope"] == "scene" {
		key.Scene = scene.ID
	}
	return b.deliverEffectBoundary(key, "", 0)
}

func (e TimedEffect) hasBoundary() bool { return e.Deadline != nil || e.Clock != nil }

func sameEffectBoundary(a, b TimedEffect) bool {
	return a.Deadline == b.Deadline && a.Clock == b.Clock && (!a.hasBoundary() || a.Paused == b.Paused)
}

func changedEffectBoundaries(a, b []TimedEffect) bool {
	return !slices.EqualFunc(a, b, sameEffectBoundary)
}
