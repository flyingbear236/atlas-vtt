package main

import (
	"math"
	"strconv"
	"strings"
)

// Only the explicitly selected character's committed numeric writes are
// announced. No formulas, item IDs, or before/after values travel in this event.
type actionImpact struct {
	Name     string `json:"name"`
	Delta    string `json:"delta"`
	Negative bool   `json:"negative"`
}

func actionImpacts(plan *ActionChangePlan, target *ActionInstanceRef, stats map[string]StatDefinition) []actionImpact {
	if plan == nil || target == nil || target.CharacterID == "" || target.ItemID != "" || target.ElementID != "" {
		return nil
	}
	var impacts []actionImpact
	for _, change := range plan.Changes {
		if change.Instance != *target || change.Before.Type() != change.After.Type() {
			continue
		}
		var delta string
		var negative bool
		switch change.Before.Type() {
		case StatTypeInteger:
			d := change.After.Integer() - change.Before.Integer() // both values are safe integers
			if d == 0 {
				continue
			}
			delta, negative = strconv.FormatInt(d, 10), d < 0
		case StatTypeNumber:
			d := change.After.Number() - change.Before.Number()
			if d == 0 || math.IsInf(d, 0) || math.IsNaN(d) {
				continue
			}
			delta, negative = strconv.FormatFloat(d, 'g', 12, 64), d < 0
		default:
			continue
		}
		name := change.Field
		if path, err := parseRulesetPath(change.Field); err == nil && len(path) >= 3 && path[0] == "stat" {
			id := rulesetPath(path[1 : len(path)-1])
			name = strings.TrimSpace(stats[id].Name)
			if name == "" {
				name = "stat." + id
			}
			if path[len(path)-1] == "base" && stats[id].IsResource() {
				name += " (макс.)"
			}
			if stats[id].Movement && change.Before.Type() == StatTypeInteger {
				delta = strconv.FormatFloat(float64(change.After.Integer()-change.Before.Integer())/1000, 'f', -1, 64)
				name += " (м)"
			}
		}
		impacts = append(impacts, actionImpact{Name: name, Delta: delta, Negative: negative})
	}
	return impacts
}

// Compare committed effective values, rather than only declared writes. This
// covers equipment, modifiers, periodic effects and derived resource maxima.
func effectiveStatImpacts(before, after CharacterInstance, registry EffectiveRegistry) []actionImpact {
	if before.ID == "" || after.ID == "" {
		return nil
	}
	old, err := characterStatsForRegistry(before, registry)
	if err != nil {
		return nil
	}
	next, err := characterStatsForRegistry(after, registry)
	if err != nil {
		return nil
	}
	ref := ActionInstanceRef{CharacterID: after.ID}
	plan := &ActionChangePlan{}
	for _, key := range sortedDefinitionIDs(next.Stats) {
		if v, ok := old.Stats[key]; ok && v != next.Stats[key] {
			plan.Changes = append(plan.Changes, ActionChange{Instance: ref, Field: "stat." + key + ".base", Before: v, After: next.Stats[key]})
		}
	}
	for _, key := range sortedDefinitionIDs(next.Resources) {
		if v, ok := old.Resources[key]; ok {
			// Movement is a physical distance; don't expose internal millimetres
			// as generic hit text or animate routine turn refills.
			n := next.Resources[key]
			if !registry.Stats[key].Movement && !registry.Stats[key].Budget && v.Current != n.Current {
				plan.Changes = append(plan.Changes, ActionChange{Instance: ref, Field: "stat." + key + ".current", Before: v.Current, After: n.Current})
			}
			if v.Initial != n.Initial {
				plan.Changes = append(plan.Changes, ActionChange{Instance: ref, Field: "stat." + key + ".base", Before: v.Initial, After: n.Initial})
			}
		}
	}
	return actionImpacts(plan, &ref, registry.Stats)
}

// Only send deltas for loaded, visible token representations. No source IDs
// or coordinates of hidden areas are sent. A single event per character and
// commit also coalesces multiple periodic writes and derived changes.
type effectiveImpactTarget struct {
	TargetID string         `json:"targetId"`
	ActorID  string         `json:"actorId,omitempty"`
	Changes  []actionImpact `json:"changes"`
}

func (s *Server) publishEffectiveImpacts(ss *Session, changed map[string][]actionImpact, executionID, actorID, selectedTarget string, action *actionJournalEntry) {
	if len(changed) == 0 {
		return
	}
	ids := sortedDefinitionIDs(changed)
	for p := range s.peers {
		if p.session != ss.ID || p.sceneID == "" || p.region == nil || action != nil && action.GMOnly && peerUsesPlayerProjection(p) {
			continue
		}
		a := audienceForAction(ss, p)
		if a.scene == nil {
			continue
		}
		source, hasRoll, hasMessage := "", false, false
		if action != nil && p.sceneID == action.SceneID {
			if event, ok := a.project(action); ok {
				hasRoll, hasMessage = event.Roll != nil, len(event.Messages) > 0
				if actorID != "" && a.seesCharacter(actorID, false) {
					source = actorID
				}
			}
		}
		var targets []effectiveImpactTarget
		for _, cid := range ids {
			changes := changed[cid]
			if len(changes) == 0 || !a.seesCharacter(cid, false) {
				continue
			}
			visible := false
			for ref := range ss.characterReferences[cid] {
				if ref.SceneID == p.sceneID {
					if tok, ok := a.scene.Tokens[ref.TokenID]; ok && tokenLoadedForPeer(p, a.scene, tok) {
						visible = true
						break
					}
				}
			}
			if !visible {
				continue
			}
			from := ""
			if cid == selectedTarget {
				from = source
			}
			// Animation is best effort, bounded independently of mechanics.
			targets = append(targets, effectiveImpactTarget{cid, from, changes[:min(len(changes), 16)]})
			if len(targets) >= 32 {
				break
			}
		}
		if len(targets) > 0 {
			s.send(p, map[string]any{"type": "actionImpactBatch", "executionId": executionID, "sceneId": p.sceneID, "targets": targets, "hasRoll": hasRoll, "hasMessage": hasMessage})
		}
	}
}

// Include only names of referenced mechanics, not the entire ruleset registry.
func sheetReferenceNames(session *Session, registry EffectiveRegistry, actions map[string]ActionDefinition, items map[string]inventorySheetDetail, direct []inventorySheetEffect, timed []timedEffectView) map[string]string {
	names := map[string]string{}
	add := func(raw string) {
		parts, err := parseRulesetPath(raw)
		if err != nil || len(parts) < 2 {
			return
		}
		if parts[0] == "actor" || parts[0] == "target" {
			parts = parts[1:]
		}
		if len(parts) < 2 {
			return
		}
		for end := len(parts); end >= 2; end-- {
			id := rulesetPath(parts[1:end])
			var name string
			var fields *RulesetFields
			switch parts[0] {
			case "stat":
				def, ok := registry.Stats[id]
				if !ok {
					continue
				}
				name, fields = def.Name, def.V04
			case "action":
				def, ok := registry.Actions[id]
				if !ok {
					continue
				}
				name, fields = def.Name, def.V04
			default:
				return
			}
			name = strings.TrimSpace(name)
			if name == "" {
				return
			}
			if end < len(parts) {
				suffix := rulesetPath(parts[end:])
				label := suffix
				switch suffix {
				case "base", "current", "default":
					label = ""
				case "bonus":
					label = "Бонус"
				case "roll":
					label = "Бросок"
				}
				if fields != nil && len(parts)-end == 1 {
					if field, ok := fields.values[parts[end]].(map[string]any); ok {
						if v, ok := field["name"].(string); ok && strings.TrimSpace(v) != "" {
							label = v
						}
					}
				}
				if label != "" {
					name += " · " + label
				}
			}
			names[raw] = name
			names[rulesetPath(parts)] = name
			return
		}
	}
	for _, effect := range timed {
		for _, target := range effect.Targets {
			add(target)
		}
	}
	for _, effect := range direct {
		for _, target := range effect.Targets {
			add(target)
		}
	}
	for _, item := range items {
		for _, effect := range item.Effects {
			for _, target := range effect.Targets {
				add(target)
			}
		}
	}
	for id := range actions {
		if plan, ok := session.Ruleset.actionPlans[id]; ok {
			for _, block := range []actionConsequences{plan.direct, plan.onSuccess, plan.onFail} {
				for _, apply := range block.apply {
					add(rulesetPath(apply.path))
				}
			}
		}
	}
	return names
}
