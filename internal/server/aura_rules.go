package server

import (
	"fmt"
	"slices"
	"time"

	defs "planar/internal/definition"
	"planar/internal/dice"
	"planar/internal/rulesource"
)

// The circle uses a token or a map point as its center. Identity and
// encounter history are server-owned.
type auraRule struct {
	Combat       string   `json:"combat,omitempty"`
	Outside      string   `json:"outside,omitempty"`
	Continuation string   `json:"continuation,omitempty"`
	Limit        string   `json:"limit,omitempty"`
	Priority     int64    `json:"priority,omitempty"`
	Trigger      string   `json:"trigger,omitempty"`
	Triggers     []string `json:"triggers,omitempty"`
	Targets      string   `json:"targets,omitempty"`
	IncludeSelf  bool     `json:"includeSelf,omitempty"`
	Repeat       string   `json:"repeat,omitempty"`
	IntervalMS   int64    `json:"intervalMs,omitempty"`
	GrantSeconds int64    `json:"grantSeconds,omitempty"`
	Action       string   `json:"action,omitempty"`
	Disabled     bool     `json:"disabled,omitempty"`
}

type auraBinding struct {
	auraRule
	Controller  string `json:"controller,omitempty"`
	ParentID    string `json:"parentId,omitempty"`
	TokenID     string `json:"tokenId,omitempty"`
	CharacterID string `json:"characterId"`
	PointPlayer bool   `json:"pointPlayer,omitempty"`
	// The map is keyed by character, as are ordinary area grants. Multiple
	// tokens of one character cannot multiply a bonus or bypass a cooldown.
	Contacts  map[string]auraContact `json:"contacts,omitempty"`
	ElapsedMS int64                  `json:"elapsedMs,omitempty"`
}

type auraTriggerHistory struct {
	Turn   string `json:"turn,omitempty"`
	Round  string `json:"round,omitempty"`
	Phase  string `json:"phase,omitempty"`
	Fired  bool   `json:"fired,omitempty"`
	NextMS int64  `json:"nextMs,omitempty"`
}
type auraContact struct {
	Inside  bool                  `json:"inside,omitempty"`
	NextMS  int64                 `json:"nextMs,omitempty"` // only the inside timer
	History [4]auraTriggerHistory `json:"history,omitempty"`
}

func (r auraRule) triggerList() []string {
	if len(r.Triggers) > 0 {
		return r.Triggers
	}
	return []string{r.Trigger}
}
func (r auraRule) hasTrigger(kind string) bool {
	if len(r.Triggers) == 0 {
		return r.Trigger == kind
	}
	return slices.Contains(r.Triggers, kind)
}
func auraHistoryIndex(kind string) int {
	switch kind {
	case "enter":
		return 0
	case "exit":
		return 1
	case "turn_start":
		return 2
	case "turn_end":
		return 3
	}
	return -1
}
func auraEventKind(e auraEvent) string {
	if e.Reason == "turn_start" || e.Reason == "turn_end" {
		return e.Reason
	}
	if e.Enter {
		return "enter"
	}
	return "exit"
}
func (c auraContact) keep(r auraRule, now int64, combat bool, turn, round string) bool {
	if c.Inside {
		return true
	}
	for _, h := range c.History {
		if h.Fired || h.NextMS > now || combat && (r.Limit == "turn" && turn != "" && h.Turn == turn || r.Limit == "round" && round != "" && h.Round == round) {
			return true
		}
	}
	return false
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
	a := &auraRule{}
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
		case "triggers":
			list, valid := v.([]any)
			ok = valid && len(list) > 0 && len(list) <= 5
			if ok {
				for _, item := range list {
					kind, valid := item.(string)
					if !valid {
						ok = false
						break
					}
					a.Triggers = append(a.Triggers, kind)
				}
			}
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
	if a.Trigger != "" && len(a.Triggers) > 0 {
		return nil, fmt.Errorf("area.aura: choose trigger or triggers")
	}
	if a.Trigger == "" && len(a.Triggers) == 0 {
		a.Trigger = "inside"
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
		r.Outside == "start_combat" && (r.Combat == "off" || !r.hasTrigger("enter") && !r.hasTrigger("exit")) {
		return fmt.Errorf("Ручная проверка требует внутреннего действия на границе ауры")
	}
	seen := map[string]bool{}
	if len(r.Triggers) > 0 && r.Trigger != "" {
		return fmt.Errorf("Выберите trigger или triggers")
	}
	for _, kind := range r.triggerList() {
		if seen[kind] || !slices.Contains([]string{"inside", "enter", "exit", "turn_start", "turn_end"}, kind) {
			return fmt.Errorf("Некорректный или повторный триггер ауры: %s", kind)
		}
		seen[kind] = true
	}
	if !slices.Contains([]string{"", "opposite", "players", "npc", "all"}, r.Targets) ||
		!slices.Contains([]string{"", "each", "once", "interval"}, r.Repeat) {
		return fmt.Errorf("Некорректный режим, цели или частота ауры")
	}
	if r.IntervalMS < 0 || r.IntervalMS > maxTimedMS || r.Repeat == "interval" && r.IntervalMS == 0 || r.IntervalMS > 0 && r.Repeat != "interval" && !r.hasTrigger("inside") {
		return fmt.Errorf("Укажите положительный interval_ms для repeat = interval или периодической inside-ауры")
	}
	if spatial.BlocksVision || spatial.Actions != nil && len(*spatial.Actions) > 0 || spatial.ActorEffects != nil && len(*spatial.ActorEffects) > 0 || spatial.TargetEffects != nil && len(*spatial.TargetEffects) > 0 || spatial.CrossingEffects != nil && len(*spatial.CrossingEffects) > 0 || retain {
		return fmt.Errorf("Аура не поддерживает дым, правила пересечения статической области или сохранение после выхода")
	}
	if r.hasTrigger("inside") {
		if len(r.triggerList()) > 1 && !r.periodicInside() {
			return fmt.Errorf("Комбинация inside с другими триггерами требует interval_ms")
		}
		if r.periodicInside() {
			if r.IntervalMS < 250 {
				return fmt.Errorf("Минимальный интервал inside-ауры — 250 мс")
			}
			if !periodic || r.Action != "" || r.GrantSeconds != 0 || phase != "" || r.Combat == "manual" || r.Outside == "start_combat" || (r.Limit != "" || r.Repeat == "once") && len(r.triggerList()) == 1 || r.Continuation != "" && r.Continuation != "continue" {
				return fmt.Errorf("Периодическая inside-аура требует периодического эффекта, автоматического исполнения, без tick_at области и остановки; once и limit допустимы только для дополнительных событий")
			}
		} else if r.Action != "" || r.GrantSeconds != 0 || r.Repeat == "once" || r.Repeat == "interval" {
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
		if c.area != nil || c.door != "" || c.consume || c.removeEffect != "" && (!c.removeLink || !p.movementLink) {
			return false
		}
		if c.grant != nil {
			def := s.Registry.mechanics.effects[c.grant.effectID]
			if def == nil || def.movementLink != nil && !def.movementLink.follow || def.needsSource || def.sourceScope || c.grant.group != "" || c.grant.parent != "" ||
				c.grant.whileEquipped || def.periodic != nil && !s.areaPlayerWriteAllowed(def.periodic) {
				return false
			}
		}
		for _, op := range c.apply {
			// Reading a stat in a forced roll does not grant write access.
			if path := op.path; len(path) >= 4 && path[0] == "actor" && path[1] == "stat" && path[len(path)-1] == "base" && op.formula.traceFormula == "0" {
				stat := rulesource.Path(path[2 : len(path)-1])
				fields := s.Registry.Stats[stat].V04
				if roll := s.expressions["action."+id+".roll"]; roll != nil && fields != nil && fields.Values()["allow_aura_reset"] == true && slices.Contains(roll.Dependencies, "stat."+stat) {
					continue
				}
			}
			if !s.areaPlayerWriteAllowed(op) {
				return false
			}
		}
		return true
	}
	if !valid(p.direct) || slices.ContainsFunc(p.outcomes, func(o actionOutcomeCase) bool { return !valid(o.consequences) }) {
		return fmt.Errorf("Действие ауры %s допускает проверку, изменение текущего ресурса цели, наложение эффекта и сброс модификатора броска с allow_aura_reset", id)
	}
	return nil
}

func (s *RulesetSnapshot) validateAuraCalls() error {
	for _, p := range s.actionPlans {
		if m := p.movement; m != nil && m.area != "" {
			creator := s.actionPlans[m.area]
			if creator.selector != "select(point)" || !creator.hasAura {
				return fmt.Errorf("movement.area requires a point aura action: %s", m.area)
			}
			creator.controlledArea = true
			s.actionPlans[m.area] = creator
		}
		check := func(c actionConsequences) error {
			if c.area != nil && c.area.aura != nil {
				if s.actionPlans[c.area.aura.Action].movementLink && (p.selector != "select(point)" || c.area.aura.IncludeSelf || !c.area.aura.hasTrigger("enter") || c.area.aura.hasTrigger("exit")) {
					return fmt.Errorf("following on contact requires a point aura with enter, without exit or include_self")
				}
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

func (b *effectClockBatch) runAuraAction(scene *Scene, event auraEvent, action string) error {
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
	return b.resolveAuraAction(scene, event, action, gm, dice.CryptoDiceRNG{})
}

func (b *effectClockBatch) resolveAuraAction(scene *Scene, event auraEvent, action string, author *Member, rng dice.DiceRNG) error {
	cid := event.Target.CharacterInstanceID
	if _, err := b.areaRegistry(); err != nil {
		return err
	}
	req := ActionExecutionRequest{ActionID: action, CharacterID: cid}
	result, err := executeActionFrame(b.ss, scene.ID, author, req, rng, nil, nil, &actionCallContext{child: true, forcedCheck: true, aura: &event})
	if err != nil {
		return err
	}
	if b.maneuver != nil {
		b.recordManeuverCheck(scene, author, result)
	}
	threat := b.ss.Ruleset.actionPlans[action].threat
	if result.Plan != nil {
		for _, op := range result.Plan.Operations {
			if d := b.registry.mechanics.effects[op.EffectID]; op.Kind == "grant" && d != nil && d.threat {
				threat = true
			}
		}
		if rec := b.ss.npcRecording; rec != nil && rec.scene == scene {
			b.recordNPCLosses("Aura", result.Plan.Changes)
		}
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
	if threat {
		b.npcThreats.add(b.ss, scene, event.Target, auraPoint(event.Source), b.clockTime)
	}
	return nil
}

func (a AreaEffect) auraTime(now time.Time, ss *Session, scene *Scene) int64 {
	elapsed := a.Aura.ElapsedMS
	if !ss.EffectTimeDisabled && ss.sceneMode(scene.ID) == realTime && !a.anchor.IsZero() {
		debit := max(int64(0), now.Sub(a.anchor).Milliseconds())
		if a.RemainingMS >= 0 {
			debit = min(debit, a.RemainingMS)
		}
		elapsed += debit
	}
	return elapsed
}

// Effective role is derived from live ownership, never written to a shared preset.
func (ss *Session) effectiveTokenKind(t Token) string {
	if slices.ContainsFunc(t.OwnerIDs, func(id string) bool {
		m := ss.Members[id]
		return m != nil && !m.Revoked && !memberIsGM(m)
	}) {
		return "character"
	}
	c := ss.CharacterInstances[t.CharacterInstanceID]
	if ss.Ruleset.Registry.Presets[c.PresetID].Kind == "monster" {
		return "monster"
	}
	return "npc"
}

func (ss *Session) auraNPC(t Token) bool { return ss.effectiveTokenKind(t) != "character" }

func (r auraRule) periodicInside() bool { return r.hasTrigger("inside") && r.IntervalMS > 0 }

func (a auraRule) active(inCombat bool) bool {
	if inCombat {
		return a.Combat != "off"
	}
	return !a.Disabled && a.Outside != "off" && (a.hasTrigger("inside") || a.hasTrigger("enter") || a.hasTrigger("exit"))
}

func (ss *Session) auraTarget(a *auraBinding, source, target Token, combat ...bool) bool {
	if target.CharacterInstanceID == "" {
		return false
	}
	if source.CharacterInstanceID == target.CharacterInstanceID {
		return a.IncludeSelf && (source.ID == "" || source.ID == target.ID)
	}
	npc := ss.auraNPC(target)
	sourceNPC := source.ID == "" && !a.PointPlayer || source.ID != "" && ss.auraNPC(source)
	inCombat := len(combat) > 0 && combat[0]
	if !inCombat && npc && sourceNPC {
		return false
	}
	switch a.Targets {
	case "opposite":
		return npc != sourceNPC
	case "players":
		return !npc
	case "npc":
		return npc
	case "all":
		return true
	default:
		return !inCombat || npc != sourceNPC
	}
}

func (a AreaEffect) auraSource(scene *Scene) (Token, bool) {
	return a.auraSourceAt(scene, time.Time{})
}

func (a AreaEffect) auraSourceAt(scene *Scene, at time.Time) (Token, bool) {
	if a.Aura.TokenID == "" {
		return Token{FloorID: a.FloorID, X: a.Center.X, Y: a.Center.Y, CharacterInstanceID: a.Aura.CharacterID}, true
	}
	t := scene.tokenAt(a.Aura.TokenID, at)
	return t, t.ID != "" && t.CharacterInstanceID == a.Aura.CharacterID
}

func (a AreaEffect) auraRecipients() []string {
	var ids []string
	if a.Aura.hasTrigger("inside") && !a.Aura.periodicInside() {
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
	if ss.Ruleset.Registry.mechanics == nil || r.TokenID != "" && defs.ValidateID(r.TokenID) != nil || defs.ValidateID(r.CharacterID) != nil || r.ElapsedMS < 0 ||
		r.Controller != "" && (r.TokenID != "" || defs.ValidateID(r.Controller) != nil || r.CharacterID != a.Source.CharacterID) ||
		r.ParentID != "" && (r.Controller == "" || defs.ValidateID(r.ParentID) != nil) ||
		len(r.Contacts) > defs.MaxCharacterInstances || (r.Action != "") != (a.EffectID == "") {
		return fmt.Errorf("invalid aura binding")
	}
	for cid, c := range r.Contacts {
		if defs.ValidateID(cid) != nil || c.NextMS < 0 || slices.ContainsFunc(c.History[:], func(h auraTriggerHistory) bool { return h.NextMS < 0 }) {
			return fmt.Errorf("invalid aura contact")
		}
	}
	if err := ss.Ruleset.validateAuraAction(r.Action); err != nil {
		return err
	}
	d := ss.Ruleset.Registry.mechanics.effects[a.EffectID]
	return r.validate(a.AreaSpatial, a.RetainOnExit, a.TickAt, d != nil && d.periodic != nil)
}
