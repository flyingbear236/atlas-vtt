package server

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	defs "planar/internal/definition"
	"planar/internal/rulesource"
)

type helpRule struct {
	When                                  string
	Effect, Kind, Tag, Modifier, Strategy string
	Bonus, Sides                          int64
	Early, Self, Recipient                bool
	Price                                 rerollRule
	Program                               *Expression
}

// Legacy prepared actions already express an explicit choice at preparation.
// In particular auto=true never introduces a second question.
func (r *reactionRule) parsePolicies(f map[string]any) error {
	r.Timeout = 8 * time.Second
	if v, ok := f["timeout"]; ok {
		n, ok := v.(int64)
		if !ok || n < 1 || n > 600 {
			return fmt.Errorf("reaction.timeout: expected 1–600 seconds")
		}
		r.Timeout = time.Duration(n) * time.Second
	}
	if v, ok := f["interrupt"]; ok {
		tag, ok := v.(string)
		if !ok || r.Trigger != "defend" || defs.ValidateID(tag) != nil {
			return fmt.Errorf("reaction.interrupt: expected action tag for defend")
		}
		r.Interrupt = tag
	}
	if v, ok := f["policies"]; ok {
		list, err := rulesource.Strings(v, "reaction.policies", false)
		if err != nil || len(list) == 0 || len(list) > 3 {
			return fmt.Errorf("reaction.policies: expected one to three modes")
		}
		for _, mode := range list {
			if mode != "manual" && mode != "ask" && mode != "auto" || slices.Contains(r.Policies, mode) {
				return fmt.Errorf("reaction.policies: invalid or duplicate mode")
			}
			r.Policies = append(r.Policies, mode)
		}
	} else if r.Trigger == "check" || r.Trigger == "before_exit" || f["policy"] != nil {
		r.Policies = []string{"manual", "ask"}
	} else {
		r.Policy = "ask"
		if r.Auto {
			r.Policy = "auto"
		}
		r.Policies = []string{r.Policy}
	}
	if _, old := f["auto"]; old && (f["policies"] != nil || f["policy"] != nil || r.Trigger == "check") {
		return fmt.Errorf("reaction.auto: use policy with policies")
	}
	if v, ok := f["policy"]; ok {
		mode, ok := v.(string)
		if !ok || !slices.Contains(r.Policies, mode) {
			return fmt.Errorf("reaction.policy: not permitted by policies")
		}
		r.Policy = mode
	}
	if r.Policy == "" {
		if !slices.Contains(r.Policies, "manual") {
			return fmt.Errorf("reaction.policy: missing manual fallback")
		}
		r.Policy = "manual"
	}
	if r.Trigger != "check" {
		for _, k := range []string{"effect", "kind", "tag", "bonus", "sides", "modifier", "strategy", "early", "self", "when"} {
			if f[k] != nil {
				return fmt.Errorf("reaction.%s requires check", k)
			}
		}
		return nil
	}
	recipient := r.Targets == "recipient"
	if !r.Only || !r.Visibility || r.Radius <= 0 || r.Radius > maxVisionWorldRadius || r.Priority < -10000 || r.Priority > 10000 || !recipient && r.Targets != "all" && r.Targets != "allies" {
		return fmt.Errorf("reaction.check: expected only, visibility, radius and targets all, allies or recipient")
	}
	for _, k := range []string{"min_radius", "angle", "end_turn", "prepare_cost", "reserve_cost", "uses"} {
		if f[k] != nil {
			return fmt.Errorf("reaction.%s: not a preparation", k)
		}
	}
	h := &helpRule{Recipient: recipient}
	for k, dst := range map[string]*string{"effect": &h.Effect, "kind": &h.Kind, "tag": &h.Tag, "modifier": &h.Modifier, "strategy": &h.Strategy, "when": &h.When} {
		if v, ok := f[k]; ok {
			s, ok := v.(string)
			if !ok || strings.TrimSpace(s) == "" || k != "modifier" && defs.ValidateID(s) != nil {
				return fmt.Errorf("reaction.%s: invalid value", k)
			}
			*dst = s
		}
	}
	for k, dst := range map[string]*bool{"early": &h.Early, "self": &h.Self} {
		if v, ok := f[k]; ok {
			b, ok := v.(bool)
			if !ok {
				return fmt.Errorf("reaction.%s: expected boolean", k)
			}
			*dst = b
		}
	}
	if recipient && (h.Self || h.Kind == "" && h.Tag == "" || h.Effect != "bonus" && h.Effect != "reply" && h.Effect != "reduce") {
		return fmt.Errorf("reaction.recipient: specify kind or tag and bonus, reduce or reply, without self")
	}
	if h.Effect == "reply" {
		if !recipient || h.When != "success" && h.When != "failure" || h.Strategy != "actor" && h.Strategy != "choose" ||
			h.Strategy == "choose" && slices.Contains(r.Policies, "auto") || f["bonus"] != nil || f["sides"] != nil || h.Modifier != "" {
			return fmt.Errorf("reaction.reply: expected recipient, when success/failure, strategy actor or non-automatic choose")
		}
	} else if h.When != "" {
		return fmt.Errorf("reaction.when requires reply")
	} else if h.Effect == "bonus" || h.Effect == "reduce" {
		h.Bonus, _ = f["bonus"].(int64)
		if h.Effect == "reduce" && (!recipient || h.Kind == "" || h.Bonus >= 0) {
			return fmt.Errorf("reaction.reduce: expected recipient, kind and a negative bonus")
		}
		if h.Bonus == 0 || h.Bonus < 0 && !recipient || h.Bonus < -defs.MaxSafeInteger || h.Bonus > defs.MaxSafeInteger || f["sides"] != nil || h.Modifier != "" || h.Strategy != "" {
			return fmt.Errorf("reaction.bonus: expected a nonzero bonus, negative only for recipient")
		}
	} else {
		h.Sides, _ = f["sides"].(int64)
		if h.Sides < 2 || h.Sides > defs.MaxExpressionSides || h.Early && h.Effect != "choose_die" || f["bonus"] != nil {
			return fmt.Errorf("reaction.sides: expected die size without early bonus")
		}
		switch h.Effect {
		case "choose_die":
			if h.Modifier != "" || h.Strategy != "" && h.Strategy != "higher" || h.Strategy == "" && slices.Contains(r.Policies, "auto") {
				return fmt.Errorf("reaction.strategy: automatic choice requires higher, without modifier")
			}
		case "best_total":
			if h.Strategy != "" {
				return fmt.Errorf("reaction.strategy: not used by best_total")
			}
		default:
			return fmt.Errorf("reaction.effect: expected bonus, choose_die or best_total")
		}
	}
	r.Help = h
	return nil
}

type reactionPreference struct {
	Mode      string `json:"mode"`
	Registry  uint64 `json:"registry,omitempty"`
	Owners    string `json:"owners,omitempty"`
	Object    string `json:"object,omitempty"`
	Character string `json:"character,omitempty"`
}

type reactionPolicyEdit struct {
	ActionSource
	TokenID string `json:"tokenId"`
	Mode    string `json:"mode"`
}

func policyKey(src ActionSource) string { return src.ActionID + "|" + src.SourceID }

func preferenceContext(ss *Session, t Token, src ActionSource, registry EffectiveRegistry) reactionPreference {
	pref := reactionPreference{Registry: ss.RegistryRevision, Owners: strings.Join(t.OwnerIDs, "\x00"), Character: t.CharacterInstanceID}
	if src.SourceID != "" {
		item, _ := findInventoryItem(effectiveCharacterConfig(ss.CharacterInstances[t.CharacterInstanceID], registry), src.SourceID)
		pref.Object = item.ObjectID
	}
	return pref
}

func (r *reactionRule) policy(ss *Session, t Token, src ActionSource, registry EffectiveRegistry) (string, bool) {
	saved, ok := ss.CharacterInstances[t.CharacterInstanceID].ReactionPolicies[policyKey(src)]
	if ok && slices.Contains(r.Policies, saved.Mode) {
		context := preferenceContext(ss, t, src, registry)
		context.Mode = saved.Mode
		if context == saved {
			return saved.Mode, true
		}
	}
	return r.Policy, false
}

func (c *CharacterInstance) forgetItemReactions(itemID string) {
	if len(c.ReactionPolicies) == 0 {
		return
	}
	c.ReactionPolicies = maps.Clone(c.ReactionPolicies)
	maps.DeleteFunc(c.ReactionPolicies, func(key string, _ reactionPreference) bool {
		_, source, _ := strings.Cut(key, "|")
		return source == itemID
	})
}

func applyReactionPolicy(ss *Session, m *Member, sceneID string, c Command, reg EffectiveRegistry, mutation *characterMutation) error {
	edit := c.ReactionPolicy
	scene := ss.Scenes[sceneID]
	unavailable := fmt.Errorf("Настройка реакции недоступна")
	if edit == nil || scene == nil || !sceneVisible(scene, m) || m.Revoked {
		return unavailable
	}
	t := scene.Tokens[edit.TokenID]
	inst := ss.CharacterInstances[c.CharacterID]
	rule := ss.Ruleset.actionPlans[edit.ActionID].reaction
	if t.ID == "" || inst.ID == "" || t.CharacterInstanceID != inst.ID || !memberCanControlToken(m, t) || rule == nil || len(rule.Policies) < 2 || edit.Mode != "" && !slices.Contains(rule.Policies, edit.Mode) {
		return unavailable
	}
	if !grantedReaction(inst, reg, edit.ActionSource) {
		return unavailable
	}
	key := policyKey(edit.ActionSource)
	inst.ReactionPolicies = maps.Clone(inst.ReactionPolicies)
	maps.DeleteFunc(inst.ReactionPolicies, func(_ string, pref reactionPreference) bool {
		return pref.Registry != ss.RegistryRevision || pref.Character != inst.ID
	})
	if edit.Mode == "" {
		delete(inst.ReactionPolicies, key)
	} else {
		if inst.ReactionPolicies == nil {
			inst.ReactionPolicies = map[string]reactionPreference{}
		}
		pref := preferenceContext(ss, t, edit.ActionSource, reg)
		pref.Mode = edit.Mode
		inst.ReactionPolicies[key] = pref
		if len(inst.ReactionPolicies) > maxPreparedActions {
			return unavailable
		}
	}
	mutation.setInstance(inst)
	mutation.resultCharacterID = inst.ID
	return nil
}

func sheetReactionPolicies(ss *Session, m *Member, inst CharacterInstance, effective EffectiveCharacter, reg EffectiveRegistry) map[string]reactionPreference {
	if len(inst.ReactionPolicies) == 0 {
		return nil
	}
	var result map[string]reactionPreference
	for _, src := range effective.ActionSources {
		rule := ss.Ruleset.actionPlans[src.ActionID].reaction
		if rule == nil {
			continue
		}
		for ref := range ss.characterReferences[inst.ID] {
			scene := ss.Scenes[ref.SceneID]
			if scene == nil || !sceneVisible(scene, m) {
				continue
			}
			t := scene.Tokens[ref.TokenID]
			if mode, ok := rule.policy(ss, t, src, reg); ok && memberCanControlToken(m, t) {
				if result == nil {
					result = map[string]reactionPreference{}
				}
				result[policyKey(src)] = reactionPreference{Mode: mode}
				break
			}
		}
	}
	return result
}

// Check grants without computing derived stats for every nearby token.
func grantedReaction(inst CharacterInstance, reg EffectiveRegistry, src ActionSource) bool {
	if reg.mechanics == nil {
		return false
	}
	has := func(ids []string) bool {
		for _, id := range ids {
			if slices.Contains(reg.mechanics.actionLeaves[id], src.ActionID) {
				return true
			}
		}
		return false
	}
	if src.SourceID != "" {
		item, ok := findInventoryItem(effectiveCharacterConfig(inst, reg), src.SourceID)
		return ok && item.Equipped && has(reg.mechanics.objects[item.ObjectID].actions)
	}
	if inst.Generation != nil {
		for _, s := range inst.Generation.Sources {
			if has(s.Actions) {
				return true
			}
		}
	}
	if inst.Materialized != nil {
		return has(inst.Materialized.ActionIDs)
	}
	return has(reg.Presets[inst.PresetID].ActionIDs)
}
