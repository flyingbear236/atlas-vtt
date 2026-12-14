package server

import (
	"fmt"
	"slices"
	"time"

	defs "planar/internal/definition"
	"planar/internal/dice"
	"planar/internal/rulesource"
)

// A persistent circle can be bound to the acting token. Only this compact
// configuration is authorable. Identity and encounter history are server-owned.
type auraRule struct {
	Combat       string `json:"combat,omitempty"`
	Outside      string `json:"outside,omitempty"`
	Continuation string `json:"continuation,omitempty"`
	Limit        string `json:"limit,omitempty"`
	Priority     int64  `json:"priority,omitempty"`
	Trigger      string `json:"trigger"`
	Targets      string `json:"targets,omitempty"`
	IncludeSelf  bool   `json:"includeSelf,omitempty"`
	Repeat       string `json:"repeat,omitempty"`
	IntervalMS   int64  `json:"intervalMs,omitempty"`
	GrantSeconds int64  `json:"grantSeconds,omitempty"`
	Action       string `json:"action,omitempty"`
	Disabled     bool   `json:"disabled,omitempty"`
}

type auraBinding struct {
	auraRule
	TokenID     string `json:"tokenId"`
	CharacterID string `json:"characterId"`
	// The map is keyed by character, as are ordinary area grants. Multiple
	// tokens of one character cannot multiply a bonus or bypass a cooldown.
	Contacts  map[string]auraContact `json:"contacts,omitempty"`
	ElapsedMS int64                  `json:"elapsedMs,omitempty"`
}

type auraContact struct {
	Turn   string `json:"turn,omitempty"`
	Round  string `json:"round,omitempty"`
	Phase  string `json:"phase,omitempty"`
	Inside bool   `json:"inside,omitempty"`
	Fired  bool   `json:"fired,omitempty"`
	NextMS int64  `json:"nextMs,omitempty"`
}

func readAuraRule(fields map[string]any) (*auraRule, error) {
	raw, exists := fields["aura"]
	if !exists {
		return nil, nil
	}
	f, ok := raw.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("area.aura must be a table")
	}
	a := &auraRule{Trigger: "inside"}
	for key, v := range f {
		ok = false
		switch key {
		case "combat":
			a.Combat, ok = v.(string)
		case "outside":
			a.Outside, ok = v.(string)
		case "continuation":
			a.Continuation, ok = v.(string)
		case "limit":
			a.Limit, ok = v.(string)
		case "priority":
			a.Priority, ok = v.(int64)
		case "trigger":
			a.Trigger, ok = v.(string)
		case "targets":
			a.Targets, ok = v.(string)
		case "include_self":
			a.IncludeSelf, ok = v.(bool)
		case "repeat":
			a.Repeat, ok = v.(string)
		case "interval_ms":
			a.IntervalMS, ok = v.(int64)
		case "grant_seconds":
			a.GrantSeconds, ok = v.(int64)
		case "disabled":
			a.Disabled, ok = v.(bool)
		case "action":
			ref, _ := v.(string)
			parts, err := rulesource.ParsePath(ref)
			if err == nil && len(parts) > 1 && parts[0] == "action" {
				a.Action = rulesource.Path(parts[1:])
				ok = true
			}
		}
		if !ok {
			return nil, fmt.Errorf("invalid area.aura.%s", key)
		}
	}
	return a, nil
}

func (r auraRule) validate(spatial AreaSpatial, retain bool, phase string, periodic bool) error {
	if !slices.Contains([]string{"", "auto", "manual", "off"}, r.Combat) ||
		!slices.Contains([]string{"", "auto", "off", "start_combat"}, r.Outside) ||
		!slices.Contains([]string{"", "continue", "stop", "choice"}, r.Continuation) ||
		!slices.Contains([]string{"", "turn", "round"}, r.Limit) || r.Priority < -1000 || r.Priority > 1000 {
		return fmt.Errorf("Некорректные правила ауры для боя")
	}
	if (r.Combat == "manual" || r.Outside == "start_combat") && r.Action == "" ||
		r.Outside == "start_combat" && (r.Combat == "off" || r.Trigger != "enter" && r.Trigger != "exit") {
		return fmt.Errorf("Ручная проверка требует внутреннего действия на границе ауры")
	}
	if !slices.Contains([]string{"inside", "enter", "exit", "turn_start", "turn_end"}, r.Trigger) ||
		!slices.Contains([]string{"", "opposite", "players", "npc", "all"}, r.Targets) ||
		!slices.Contains([]string{"", "each", "once", "interval"}, r.Repeat) {
		return fmt.Errorf("Некорректный режим, цели или частота ауры")
	}
	if r.IntervalMS < 0 || r.IntervalMS > maxTimedMS || (r.Repeat == "interval") != (r.IntervalMS > 0) {
		return fmt.Errorf("Интервал ауры требует положительного interval_ms только для repeat = interval")
	}
	if spatial.BlocksVision || spatial.Actions != nil && len(*spatial.Actions) > 0 || spatial.ActorEffects != nil && len(*spatial.ActorEffects) > 0 || spatial.TargetEffects != nil && len(*spatial.TargetEffects) > 0 || spatial.CrossingEffects != nil && len(*spatial.CrossingEffects) > 0 || retain {
		return fmt.Errorf("Аура не поддерживает дым, правила пересечения статической области или сохранение после выхода")
	}
	if r.Trigger == "inside" {
		if r.Action != "" || r.GrantSeconds != 0 || r.Repeat == "once" || r.Repeat == "interval" {
			return fmt.Errorf("Для постоянного воздействия выберите эффект без ограничения входов")
		}
	} else {
		if phase != "" {
			return fmt.Errorf("Для входа и выхода не задавайте tick_at")
		}
		if r.Action != "" || periodic {
			if r.GrantSeconds != 0 {
				return fmt.Errorf("Мгновенное действие ауры не требует grant_seconds")
			}
		} else if r.GrantSeconds != -1 && (r.GrantSeconds < 1 || r.GrantSeconds > maxTimedMS/1000) {
			return fmt.Errorf("Для модификатора при входе или выходе задайте grant_seconds в секундах или −1")
		}
	}
	return nil
}

// Only an atomic, recipient-local, cost-free ruleset subaction can be
// dispatched automatically. Its ordinary roll, outcomes and grants are used.
func (s *RulesetSnapshot) validateAuraAction(id string) error {
	if id == "" {
		return nil
	}
	p, ok := s.actionPlans[id]
	if !ok || !p.callOnly || p.selector != "self" || len(p.steps)+len(p.costs)+len(p.modes) != 0 || p.spatial() {
		return fmt.Errorf("Действие ауры %s должно быть внутренним, с целью self, без этапов и стоимости", id)
	}
	valid := func(c actionConsequences) bool {
		if c.area != nil || c.door != "" || c.consume {
			return false
		}
		if c.grant != nil {
			def := s.Registry.mechanics.effects[c.grant.effectID]
			if def == nil || def.needsSource || def.sourceScope || def.periodic != nil && !s.areaPlayerWriteAllowed(def.periodic) {
				return false
			}
		}
		for _, op := range c.apply {
			if !s.areaPlayerWriteAllowed(op) {
				return false
			}
		}
		return true
	}
	if !valid(p.direct) || slices.ContainsFunc(p.outcomes, func(o actionOutcomeCase) bool { return !valid(o.consequences) }) {
		return fmt.Errorf("Действие ауры %s допускает проверку, изменение текущего ресурса цели и наложение эффекта", id)
	}
	return nil
}

func (s *RulesetSnapshot) validateAuraCalls() error {
	for _, p := range s.actionPlans {
		check := func(c actionConsequences) error {
			if c.area != nil && c.area.aura != nil {
				return s.validateAuraAction(c.area.aura.Action)
			}
			return nil
		}
		if err := check(p.direct); err != nil {
			return err
		}
		for _, v := range p.outcomes {
			if err := check(v.consequences); err != nil {
				return err
			}
		}
		for _, v := range p.steps {
			if err := check(v.consequences); err != nil {
				return err
			}
		}
	}
	return nil
}

func (b *effectClockBatch) runAuraAction(scene *Scene, cid, action string) error {
	if err := b.ss.Ruleset.validateAuraAction(action); err != nil {
		return err
	}
	var gm *Member
	for _, id := range defs.SortedIDs(b.ss.Members) {
		if m := b.ss.Members[id]; memberIsGM(m) {
			gm = m
			break
		}
	}
	if gm == nil {
		return fmt.Errorf("Для выполнения действия ауры нужен ведущий кампании")
	}
	return b.resolveAuraAction(scene, cid, action, gm, dice.CryptoDiceRNG{})
}

func (b *effectClockBatch) resolveAuraAction(scene *Scene, cid, action string, author *Member, rng dice.DiceRNG) error {
	if _, err := b.areaRegistry(); err != nil {
		return err
	}
	req := ActionExecutionRequest{ActionID: action, CharacterID: cid}
	result, err := executeActionFrame(b.ss, scene.ID, author, req, rng, nil, nil, &actionCallContext{child: true, forcedCheck: true})
	if err != nil {
		return err
	}
	if b.maneuver != nil {
		b.recordManeuverCheck(scene, author, result)
	}
	if result.Plan != nil {
		for id, c := range result.Plan.replacements {
			if id != cid {
				return fmt.Errorf("Недопустимая цель действия ауры")
			}
			b.stage(c)
			b.markMechanical(id)
		}
		if b.maneuver != nil && len(b.checks) > 0 {
			var fraction *float64
			if b.sweeping && b.maneuver.Phase == "" {
				v := b.maneuver.Fraction
				fraction = &v
			}
			b.captureImpact(b.checks[len(b.checks)-1].ExecutionID, "", cid, []string{cid}, fraction)
		}
	}
	return nil
}

func (a AreaEffect) auraTime(now time.Time, ss *Session) int64 {
	elapsed := a.Aura.ElapsedMS
	if !ss.EffectTimeDisabled && ss.CombatSceneID == "" && !a.anchor.IsZero() {
		elapsed += max(int64(0), now.Sub(a.anchor).Milliseconds())
	}
	return elapsed
}

func (ss *Session) auraNPC(t Token) bool {
	c := ss.CharacterInstances[t.CharacterInstanceID]
	kind := ss.Ruleset.Registry.Presets[c.PresetID].Kind
	if kind == "npc" || kind == "monster" {
		return true
	}
	return !slices.ContainsFunc(t.OwnerIDs, func(id string) bool {
		m := ss.Members[id]
		return m != nil && !m.Revoked && !memberIsGM(m)
	})
}

func (a auraRule) active(inCombat bool) bool {
	if inCombat {
		return a.Combat != "off"
	}
	return !a.Disabled && a.Outside != "off" && a.Trigger != "turn_start" && a.Trigger != "turn_end"
}

func (ss *Session) auraTarget(a *auraBinding, source, target Token, combat ...bool) bool {
	if target.CharacterInstanceID == "" {
		return false
	}
	if source.CharacterInstanceID == target.CharacterInstanceID {
		return a.IncludeSelf && source.ID == target.ID
	}
	npc := ss.auraNPC(target)
	if len(combat) > 0 && combat[0] && a.Targets != "" && a.Targets != "opposite" {
		return a.Targets == "all" || (a.Targets == "npc") == npc
	}
	return ss.auraNPC(source) != npc && (a.Targets != "npc" || npc) && (a.Targets != "players" || !npc)
}

func (a AreaEffect) auraSource(scene *Scene) (Token, bool) {
	t, ok := scene.Tokens[a.Aura.TokenID]
	return t, ok && t.CharacterInstanceID == a.Aura.CharacterID
}

func (a AreaEffect) auraRecipients() []string {
	var ids []string
	if a.Aura.Trigger == "inside" {
		for cid, c := range a.Aura.Contacts {
			if c.Inside {
				ids = append(ids, cid)
			}
		}
		slices.Sort(ids)
	}
	return ids
}

func (a AreaEffect) validateAura(ss *Session) error {
	r := a.Aura
	if r == nil {
		return nil
	}
	if ss.Ruleset.Registry.mechanics == nil || defs.ValidateID(r.TokenID) != nil || defs.ValidateID(r.CharacterID) != nil || r.ElapsedMS < 0 ||
		len(r.Contacts) > defs.MaxCharacterInstances || (r.Action != "") != (a.EffectID == "") {
		return fmt.Errorf("invalid aura binding")
	}
	for cid, c := range r.Contacts {
		if defs.ValidateID(cid) != nil || c.NextMS < 0 {
			return fmt.Errorf("invalid aura contact")
		}
	}
	if err := ss.Ruleset.validateAuraAction(r.Action); err != nil {
		return err
	}
	d := ss.Ruleset.Registry.mechanics.effects[a.EffectID]
	return r.validate(a.AreaSpatial, a.RetainOnExit, a.TickAt, d != nil && d.periodic != nil)
}
