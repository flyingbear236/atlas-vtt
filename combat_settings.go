package main

import "fmt"

// A token state compares a typed effective stat (current value for resources).
// Campaign entries override ruleset entries by (stat ID, rule ID).
type TokenStateRule struct {
	ID       string     `json:"id"`
	StatID   string     `json:"statId"`
	Operator string     `json:"operator,omitempty"`
	Value    *StatValue `json:"value,omitempty"`
	Label    string     `json:"label,omitempty"`
	Color    string     `json:"color,omitempty"`
	Block    bool       `json:"block"`
	Priority int        `json:"priority,omitempty"`
	Disabled bool       `json:"disabled,omitempty"`
}
type CombatSettings struct {
	ActionRollMode string                        `json:"actionRollMode,omitempty"`
	TurnIndicator  string                        `json:"turnIndicator,omitempty"`
	Revision       uint64                        `json:"revision"`
	TokenStates    []TokenStateRule              `json:"tokenStates,omitempty"`
	Refills        map[string]string             `json:"refills,omitempty"`
	Costs          map[string]map[string]float64 `json:"costs,omitempty"`
}
type CombatStatus struct {
	Label string `json:"label"`
	Color string `json:"color"`
	Block bool   `json:"block"`
}

func numericResource(d StatDefinition) bool {
	return d.IsResource() && (d.Type == StatTypeInteger || d.Type == StatTypeNumber)
}

const maxTokenStateRules = 64

type tokenStateKey struct{ stat, id string }

func (r TokenStateRule) key() tokenStateKey { return tokenStateKey{r.StatID, r.ID} }

func validateTokenStateRule(r TokenStateRule, d StatDefinition) error {
	invalid := func() error {
		return fmt.Errorf("некорректное состояние токена %q характеристики %q", r.ID, r.StatID)
	}
	if validateID(r.ID) != nil || d.ID == "" || r.StatID != d.ID {
		return invalid()
	}
	switch d.Type {
	case StatTypeInteger, StatTypeNumber, StatTypeBoolean, StatTypeString:
	default:
		return invalid()
	}
	if r.Disabled {
		return nil
	}
	if r.Value == nil || ValidateStatValueForDefinition(d, *r.Value) != nil || validateText("label", r.Label, 80, false) != nil || !resourceOverlayColorPattern.MatchString(r.Color) || r.Priority < -1000000 || r.Priority > 1000000 {
		return invalid()
	}
	switch r.Operator {
	case "==", "!=":
	case "<", "<=", ">", ">=":
		if d.Type != StatTypeInteger && d.Type != StatTypeNumber {
			return invalid()
		}
	default:
		return invalid()
	}
	return nil
}

// The rules are kept with the stat definition so normal ruleset file
// manifests, replacement and serialization preserve them automatically.
func rulesetTokenStates(id string, d StatDefinition) ([]TokenStateRule, error) {
	if d.V04 == nil {
		return nil, nil
	}
	raw, exists := d.V04.values["token_states"]
	if !exists {
		return nil, nil
	}
	items, ok := raw.([]any)
	if !ok || len(items) > maxTokenStateRules {
		return nil, fmt.Errorf("stat.%s.token_states must be an array of at most %d rules", id, maxTokenStateRules)
	}
	out := make([]TokenStateRule, 0, len(items))
	seen := map[string]bool{}
	for _, item := range items {
		f, ok := item.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("stat.%s.token_states requires tables", id)
		}
		r := TokenStateRule{StatID: id}
		var err error
		if r.ID, err = rulesetString(f, "id", true); err != nil {
			return nil, err
		}
		if r.Operator, err = rulesetString(f, "operator", true); err != nil {
			return nil, err
		}
		if r.Label, err = rulesetString(f, "label", true); err != nil {
			return nil, err
		}
		if r.Color, err = rulesetString(f, "color", true); err != nil {
			return nil, err
		}
		v, err := tomlStatValue(f["value"], d.Type)
		if err != nil {
			return nil, fmt.Errorf("stat.%s.token_states.%s: %w", id, r.ID, err)
		}
		r.Value = &v
		if raw, exists := f["blocks_combat"]; exists {
			b, ok := raw.(bool)
			if !ok {
				return nil, fmt.Errorf("blocks_combat must be boolean")
			}
			r.Block = b
		}
		if raw, exists := f["priority"]; exists {
			n, ok := raw.(int64)
			if !ok || n < -1000000 || n > 1000000 {
				return nil, fmt.Errorf("invalid token state priority")
			}
			r.Priority = int(n)
		}
		for k := range f {
			switch k {
			case "id", "operator", "value", "label", "color", "blocks_combat", "priority":
			default:
				return nil, fmt.Errorf("unknown token state field %q", k)
			}
		}
		if seen[r.ID] {
			return nil, fmt.Errorf("duplicate token state %q for stat %q", r.ID, id)
		}
		seen[r.ID] = true
		if err := validateTokenStateRule(r, d); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, nil
}

func (ss *Session) tokenStateRules(reg EffectiveRegistry) []TokenStateRule {
	var defaults []TokenStateRule
	if reg.statPlan != nil {
		defaults = reg.statPlan.tokenStates
	}
	if len(ss.CombatSettings.TokenStates) == 0 {
		return defaults
	}
	overrides := map[tokenStateKey]TokenStateRule{}
	for _, r := range ss.CombatSettings.TokenStates {
		if validateTokenStateRule(r, reg.Stats[r.StatID]) == nil {
			overrides[r.key()] = r
		}
	}
	out := make([]TokenStateRule, 0, len(defaults)+len(overrides))
	for _, r := range defaults {
		if _, exists := overrides[r.key()]; !exists {
			out = append(out, r)
		}
	}
	for _, r := range overrides {
		if !r.Disabled {
			out = append(out, r)
		}
	}
	return out
}
func hasDefaultTokenState(reg EffectiveRegistry, r TokenStateRule) bool {
	if reg.statPlan != nil {
		for _, base := range reg.statPlan.tokenStates {
			if base.key() == r.key() {
				return true
			}
		}
	}
	return false
}

func (ss *Session) hasTokenStateRules() bool {
	plan := ss.Ruleset.Registry.statPlan
	return len(ss.CombatSettings.TokenStates) > 0 || plan != nil && len(plan.tokenStates) > 0
}

func tokenStateMatches(rule TokenStateRule, v StatValue) bool {
	if rule.Disabled || rule.Value == nil || v.Type() != rule.Value.Type() {
		return false
	}
	target := *rule.Value
	switch rule.Operator {
	case "==":
		return v == target
	case "!=":
		return v != target
	}
	var cmp int
	switch v.Type() {
	case StatTypeInteger:
		cmp = compareOrdered(v.Integer(), target.Integer())
	case StatTypeNumber:
		cmp = compareOrdered(v.Number(), target.Number())
	default:
		return false
	}
	switch rule.Operator {
	case "<":
		return cmp < 0
	case "<=":
		return cmp <= 0
	case ">":
		return cmp > 0
	case ">=":
		return cmp >= 0
	}
	return false
}
func compareOrdered[T int64 | float64](a, b T) int {
	if a < b {
		return -1
	}
	if a > b {
		return 1
	}
	return 0
}

func combatStatusFor(rules []TokenStateRule, state EffectiveCharacter) *CombatStatus {
	var best *TokenStateRule
	for i := range rules {
		r := &rules[i]
		v, ok := state.Stats[r.StatID]
		if res, resource := state.Resources[r.StatID]; resource {
			v, ok = res.Current, true
		}
		if !ok || !tokenStateMatches(*r, v) {
			continue
		}
		// Blocking states always win. Within each group, larger priority wins;
		// stable IDs resolve ties independently of map iteration order.
		if best == nil || r.Block && !best.Block || r.Block == best.Block && (r.Priority > best.Priority || r.Priority == best.Priority && (r.StatID < best.StatID || r.StatID == best.StatID && r.ID < best.ID)) {
			best = r
		}
	}
	if best == nil {
		return nil
	}
	return &CombatStatus{best.Label, best.Color, best.Block}
}

// Compute resource values and only the ordinary stat addresses used by rules.
// This avoids evaluating unrelated formulas for every visible token.
func tokenStateProjection(instance CharacterInstance, preset *CharacterPresetDefinition, reg EffectiveRegistry, rules []TokenStateRule) (EffectiveCharacter, error) {
	var extra []string
	for _, r := range rules {
		d := reg.Stats[r.StatID]
		if d.V04 != nil && !d.IsResource() {
			extra = append(extra, "stat."+r.StatID)
		}
	}
	return projectCharacterStatsWithSelectedTrace(instance, preset, reg, nil, nil, true, nil, nil, extra...)
}
func (ss *Session) tokenCombatError(scene *Scene, t Token) error {
	if ss.CombatSceneID != scene.ID || t.CharacterInstanceID == "" {
		return nil
	}
	if !initiativeContains(scene, t.ID) {
		return errBudgetNotInCombat
	}
	key := combatBlockCacheKey{ss.CharacterRevision, ss.RegistryRevision, ss.CombatSettings.Revision}
	if ss.combatBlockCacheKey != key || ss.combatBlockCache == nil {
		ss.combatBlockCacheKey = key
		ss.combatBlockCache = map[string]bool{}
	}
	if blocked, ok := ss.combatBlockCache[t.CharacterInstanceID]; ok {
		if blocked {
			return errCombatTokenState
		}
		return nil
	}
	if !ss.hasTokenStateRules() {
		if len(ss.combatBlockCache) >= 256 {
			clear(ss.combatBlockCache)
		}
		ss.combatBlockCache[t.CharacterInstanceID] = false
		return nil
	}
	reg, err := rollRegistry(ss)
	if err != nil {
		return fmt.Errorf("не удалось проверить состояние персонажа")
	}
	c := ss.CharacterInstances[t.CharacterInstanceID]
	p := reg.Presets[c.PresetID]
	rules := ss.tokenStateRules(reg)
	var blockingRules []TokenStateRule
	for _, r := range rules {
		if r.Block {
			blockingRules = append(blockingRules, r)
		}
	}
	blocked := false
	if len(blockingRules) != 0 {
		state, err := tokenStateProjection(c, &p, reg, blockingRules)
		if err != nil {
			return fmt.Errorf("не удалось проверить состояние персонажа")
		}
		blocked = combatStatusFor(blockingRules, state) != nil
	}
	if len(ss.combatBlockCache) >= 256 {
		clear(ss.combatBlockCache)
	}
	ss.combatBlockCache[t.CharacterInstanceID] = blocked
	if blocked {
		return errCombatTokenState
	}
	return nil
}
func validateCombatSettings(ss *Session, c CombatSettings) error {
	if len(c.TokenStates) == 0 && len(c.Refills) == 0 && len(c.Costs) == 0 {
		return validateCombatOptions(c.ActionRollMode, c.TurnIndicator)
	}
	reg, err := rollRegistry(ss)
	if err != nil {
		return err
	}
	return validateCombatSettingsRegistry(ss.Ruleset, c, reg)
}
func validateCombatOptions(rollMode, turnIndicator string) error {
	if rollMode != "" && rollMode != "automatic" && rollMode != "manual" {
		return fmt.Errorf("неизвестный режим бросков действия")
	}
	switch turnIndicator {
	case "", "none", "highlight", "arrow":
		return nil
	default:
		return fmt.Errorf("неизвестный указатель хода")
	}
}
func validateCombatSettingsRegistry(ruleset RulesetSnapshot, c CombatSettings, reg EffectiveRegistry) error {
	if err := validateCombatOptions(c.ActionRollMode, c.TurnIndicator); err != nil {
		return err
	}
	if len(c.TokenStates) > maxTokenStateRules || len(c.Refills) > 64 || len(c.Costs) > 512 {
		return fmt.Errorf("превышен предел настроек боя")
	}
	if len(c.TokenStates) == 0 && len(c.Refills) == 0 && len(c.Costs) == 0 {
		return nil
	}
	seen := map[tokenStateKey]bool{}
	for _, r := range c.TokenStates {
		if seen[r.key()] {
			return fmt.Errorf("повтор состояния %s", r.ID)
		}
		seen[r.key()] = true
		if err := validateTokenStateRule(r, reg.Stats[r.StatID]); err != nil {
			return err
		}
		if r.Disabled && !hasDefaultTokenState(reg, r) {
			return fmt.Errorf("не найдено отключаемое правило %q", r.ID)
		}
	}
	for stat, phase := range c.Refills {
		d := reg.Stats[stat]
		if !numericResource(d) || phase != "turn_start" && phase != "turn_end" && phase != "never" {
			return fmt.Errorf("некорректное восстановление %s", stat)
		}
	}
	for action, cost := range c.Costs {
		plan, ok := ruleset.actionPlans[action]
		if !ok || len(cost) > maxCostResources {
			return fmt.Errorf("некорректная стоимость %s", action)
		}
		if plan.callOnly {
			return fmt.Errorf("стоимость внутреннего действия %s задаётся в рулсете", action)
		}
		if len(plan.modes) != 0 {
			return fmt.Errorf("снимите переопределение стоимости %s: стоимость способов задаётся в рулсете", action)
		}
		for stat, n := range cost {
			d := reg.Stats[stat]
			if !numericResource(d) || !regionNumber(n) || n < 0 {
				return fmt.Errorf("некорректная стоимость ресурса %s", stat)
			}
		}
	}
	return nil
}
func (ss *Session) refillPhase(id string, d StatDefinition) string {
	if phase, ok := ss.CombatSettings.Refills[id]; ok && d.IsResource() {
		return phase
	}
	return budgetRefill(d)
}

type CombatHUDResource struct {
	ID       string            `json:"id"`
	Name     string            `json:"name"`
	Resource EffectiveResource `json:"resource"`
	Movement bool              `json:"movement,omitempty"`
}
type CombatHUD struct {
	CanEnd    bool                `json:"canEnd"`
	Resources []CombatHUDResource `json:"resources,omitempty"`
	Status    *CombatStatus       `json:"status,omitempty"`
}

func combatHUD(ss *Session, scene *Scene, member *Member, p *peer) CombatHUD {
	var hud CombatHUD
	if ss.CombatSceneID != scene.ID {
		return hud
	}
	t := scene.Tokens[activeInitiativeToken(scene)]
	if t.ID == "" || !memberCanControlToken(member, t) || p != nil && p.playerPreview && !peerCanControlToken(p, t) {
		return hud
	}
	hud.CanEnd = true
	c := ss.CharacterInstances[t.CharacterInstanceID]
	if c.ID == "" {
		return hud
	}
	reg, err := rollRegistry(ss)
	if err != nil {
		return hud
	}
	preset := reg.Presets[c.PresetID]
	rules := ss.tokenStateRules(reg)
	state, err := tokenStateProjection(c, &preset, reg, rules)
	if err != nil {
		return hud
	}
	hud.Status = combatStatusFor(rules, state)
	for _, id := range sortedDefinitionIDs(reg.Stats) {
		d := reg.Stats[id]
		if !d.Budget && (!d.Movement || !movementBudgetRequired(ss, scene)) {
			continue
		}
		if r, ok := state.Resources[id]; ok {
			hud.Resources = append(hud.Resources, CombatHUDResource{id, d.Name, r, d.Movement})
		}
	}
	return hud
}
func combatSettingsView(ss *Session) map[string]any {
	reg, err := rollRegistry(ss)
	if err != nil {
		return nil
	}
	stats := map[string]any{}
	defaults := []TokenStateRule{}
	if reg.statPlan != nil {
		defaults = append(defaults, reg.statPlan.tokenStates...)
	}
	refills := map[string]string{}
	actions := map[string]any{}
	for _, id := range sortedDefinitionIDs(reg.Stats) {
		d := reg.Stats[id]
		stats[id] = map[string]any{"name": d.Name, "type": d.Type, "resource": d.IsResource(), "budget": d.Budget, "movement": d.Movement, "costScope": resourceCostScope(d)}
		if numericResource(d) {
			refills[id] = budgetRefill(d)
		}
	}
	for id, d := range reg.Actions {
		if plan, ok := ss.Ruleset.actionPlans[id]; ok && !plan.callOnly && d.V04 != nil {
			actions[id] = map[string]any{"name": d.Name, "cost": d.V04.values["cost"], "costScope": d.V04.values["cost_scope"], "hasModes": len(plan.modes) != 0}
		}
	}
	return map[string]any{"stats": stats, "tokenStateDefaults": defaults, "refills": refills, "actions": actions, "overrides": ss.CombatSettings}
}

func combatSettingsForMember(ss *Session, m *Member, preview bool) map[string]any {
	if !memberIsGM(m) || preview {
		return nil
	}
	return combatSettingsView(ss)
}

// Only the latest revisions are cached; never keep character data or computed registries.
type combatBlockCacheKey struct{ character, registry, settings uint64 }

func activeInitiativeToken(scene *Scene) string {
	if scene.Initiative.Active == "" {
		return ""
	}
	if _, ok := scene.Tokens[scene.Initiative.Active]; ok {
		return scene.Initiative.Active
	}
	for _, e := range scene.Initiative.Entries {
		if _, ok := scene.Tokens[e.TokenID]; ok {
			return e.TokenID
		}
	}
	return ""
}
func canFinishCombatTurn(ss *Session, scene *Scene, member *Member, cmd *InitiativeCommand) bool {
	if member == nil || member.Revoked || ss.CombatSceneID != scene.ID || cmd == nil || cmd.Operation != "next" {
		return false
	}
	t := scene.Tokens[activeInitiativeToken(scene)]
	return t.ID != "" && memberCanControlToken(member, t) && cmd.TokenID == t.ID && cmd.Round == scene.Initiative.Round && cmd.TurnID == scene.Initiative.TurnID
}

// Drop an entire invalid cost override rather than silently making an action cheaper.
func pruneCombatSettings(ss *Session, reg EffectiveRegistry) CombatSettings {
	old := ss.CombatSettings
	next := CombatSettings{Revision: old.Revision + 1, Refills: map[string]string{}, Costs: map[string]map[string]float64{}, ActionRollMode: old.ActionRollMode, TurnIndicator: old.TurnIndicator}
	for _, r := range old.TokenStates {
		if validateTokenStateRule(r, reg.Stats[r.StatID]) == nil && (!r.Disabled || hasDefaultTokenState(reg, r)) {
			next.TokenStates = append(next.TokenStates, r)
		}
	}
	for id, p := range old.Refills {
		d := reg.Stats[id]
		if numericResource(d) {
			next.Refills[id] = p
		}
	}
	for id, cost := range old.Costs {
		if plan, ok := ss.Ruleset.actionPlans[id]; !ok || plan.callOnly || len(plan.modes) != 0 {
			continue
		}
		valid := true
		for stat := range cost {
			d := reg.Stats[stat]
			if !numericResource(d) {
				valid = false
				break
			}
		}
		if valid {
			next.Costs[id] = cost
		}
	}
	return next
}
func sheetCombatSettings(ss *Session, stats map[string]StatDefinition, actions map[string]ActionDefinition) (map[string]string, map[string]map[string]float64) {
	var refills map[string]string
	var costs map[string]map[string]float64
	for id, d := range stats {
		phase := ss.refillPhase(id, d)
		_, overridden := ss.CombatSettings.Refills[id]
		if numericResource(d) && (d.Budget || d.Movement || d.Refill != "" || overridden || phase != "never") {
			if refills == nil {
				refills = map[string]string{}
			}
			refills[id] = phase
		}
	}
	for id := range actions {
		if cost, ok := ss.CombatSettings.Costs[id]; ok {
			if costs == nil {
				costs = map[string]map[string]float64{}
			}
			costs[id] = cost
		}
	}
	return refills, costs
}

func (ss *Session) characterCombatError(scene *Scene, member *Member, characterID string) error {
	if scene == nil || ss.CombatSceneID != scene.ID {
		return nil
	}
	var reason error = errBudgetNotInCombat
	for _, e := range scene.Initiative.Entries {
		t := scene.Tokens[e.TokenID]
		if t.ID != "" && t.CharacterInstanceID == characterID && memberCanControlToken(member, t) {
			if err := ss.tokenCombatError(scene, t); err == nil {
				return nil
			} else {
				reason = err
			}
		}
	}
	return reason
}
