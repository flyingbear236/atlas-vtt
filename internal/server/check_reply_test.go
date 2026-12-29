package server

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	defs "planar/internal/definition"
	geom "planar/internal/geometry"
	"planar/internal/maptools"
)

func setupReplyCombat(t *testing.T, f diceCommandFixture, rs RulesetSnapshot, action string, dice ...int) *ActionExecutionRequest {
	t.Helper()
	actor, target := "mira", "spectator"
	if action == "bow" {
		actor, target = "iska", "commander"
	}
	reg := r1Install(t, f, rs, actor, target)
	sc, ss := f.sceneA, f.session
	foe := sc.Tokens["victim"]
	foe.OwnerIDs, foe.Name, foe.X = []string{"bob"}, "", sc.Tokens["token-a"].X+4
	sc.Tokens[foe.ID] = foe
	preset := reg.Presets[target]
	twin, err := reg.newCharacterInstance("twin", &preset)
	if err != nil {
		t.Fatal(err)
	}
	twin.Name = "Страж"
	ss.CharacterInstances[twin.ID] = twin
	foe.CharacterInstanceID, foe.ID, foe.OwnerIDs, foe.X = twin.ID, "other", []string{"alice"}, foe.X+4
	sc.Tokens[foe.ID] = foe
	foe.CharacterInstanceID, foe.ID, foe.Name, foe.Hidden = "skeleton", "secret", "Скрытая цель", true
	sc.Tokens[foe.ID] = foe
	sc.rebuildRuntime()
	rebuildCharacterReferences(ss)
	dndStartCombat(t, f)
	f.rng.values = dice
	if action == "bow" {
		return workingWeaponRequest(weaponCase{actor: actor, action: action, item: action, target: target})
	}
	return &ActionExecutionRequest{ActionID: action, ModeID: "use", CharacterID: actor, ActorTokenID: "token-a", TargetTokenID: "victim", Target: &ActionInstanceRef{CharacterID: target}}
}

func TestRecipientCheck(t *testing.T) {
	base := newDiceCommandFixture(t)
	rs := loadWorkingDND(t, base)
	for _, name := range []string{"parry", "decline", "miss", "auto", "late", "manual", "critical", "marked"} {
		t.Run(name, func(t *testing.T) {
			f := newDiceCommandFixture(t)
			s, ss := f.server, f.session
			s.mu.Lock()
			defer s.mu.Unlock()
			ss.AppearancePacks = base.session.AppearancePacks
			dice := []int{10, 0}
			if name == "decline" {
				dice = append(dice, 0, 1)
			}
			if name == "critical" {
				dice = []int{19, 0, 0, 0, 0, 0}
			}
			reply := name == "miss" || name == "auto" || name == "late" || name == "manual" || name == "marked"
			if reply {
				dice = []int{1, 0, 17}
			}
			if name == "marked" {
				dice = []int{1, 0, 0, 17}
			}
			req := setupReplyCombat(t, f, rs, "bow", dice...)
			r1Resource(f, "commander", "hp", 52)
			r1Resource(f, "iska", "hp", 10)
			c := ss.CharacterInstances["iska"]
			if name == "marked" {
				c.TimedEffects = []TimedEffect{{ID: id(), EffectID: "bolt_mark", Source: ActionInstanceRef{CharacterID: "mira"}, Recipient: c.ID, RemainingMS: -1}}
			}
			ss.CharacterInstances["iska"] = WithStatOverride(c, "edge", defs.IntegerStatValue(1))
			if name == "marked" {
				ss.trackTimedCharacter(c.ID, time.Now())
			}
			if name == "parry" || name == "decline" {
				dndIskaAction(t, f, "common.sneak_choice")
			}
			if name == "auto" || name == "manual" {
				edit := Command{Type: "characterReactionSet", CharacterID: "commander", ReactionPolicy: &reactionPolicyEdit{TokenID: "victim", ActionSource: ActionSource{ActionID: "riposte"}, Mode: name}}
				if err := applyCharacterCommand(ss, ss.Members["bob"], f.sceneA.ID, edit, newCharacterMutation(ss)); err != nil {
					t.Fatal(err)
				}
			}
			if name == "manual" {
				ss.CombatSettings.ActionRollMode = "manual"
			}
			p := checkCommand(t, f, "alice", req, nil)
			if name == "manual" {
				v := checkViewFor(f, p, "bob")
				if v == nil || len(v.Help) != 2 {
					t.Fatal("early offers", v)
				}
				join := helpReply(t, v, "join")
				join.RequestID, join.TargetTokenID = v.Help[1].RequestID, "token-a"
				p = checkCommand(t, f, "bob", nil, join)
				manual := &ActionExecutionRequest{CharacterID: "commander", ActorTokenID: "victim", ActionID: "common.react", ModeID: "use"}
				if _, err := r1Prepare(f, "bob", manual, nil); err == nil {
					t.Error("manual spending ignored the pending reservation")
				}
				p = checkCommand(t, f, "alice", nil, checkReply(t, checkViewFor(f, p, "alice"), "", ""))
			} else if name != "auto" && name != "critical" {
				v := checkViewFor(f, p, "bob")
				answer := helpReply(t, v, "accept")
				if v.Help[0].Threshold != nil || checkViewFor(f, p, "alice").Help != nil || f.rng.next != 2 {
					t.Fatal("leak or extra roll", v)
				}
				if reply {
					answer.TargetTokenID = "token-a"
				} else if v.Help[0].Bonus != -3 {
					t.Fatal(v.Help)
				}
				if _, err := r1Prepare(f, "alice", nil, answer); err == nil {
					t.Fatal("attacker accepted defence")
				}
				if _, err := r1Prepare(f, "gm", nil, answer); err == nil {
					t.Fatal("GM spent player reaction")
				}
				if name == "decline" {
					answer.ChoiceID = "skip"
				}
				if name == "late" {
					activeActionProgress(p).Check.Deadline = ss.gameNow(p.SceneID, time.Now()).Add(-time.Second)
					if _, err := r1Prepare(f, "bob", nil, answer); err == nil {
						t.Fatal("late answer")
					}
					s.expireSessionActions(ss, time.Now())
					if len(ss.PendingActions) != 0 || f.rng.next != 2 || ss.CharacterInstances["iska"].ResourceCurrent["ammo"].Integer() != 19 {
						t.Fatal("timeout")
					}
					return
				}
				p = checkCommand(t, f, "bob", nil, answer)
				if _, err := r1Prepare(f, "bob", nil, answer); err == nil {
					t.Fatal("duplicate response")
				}
			}
			if name == "decline" {
				v := checkViewFor(f, p, "alice")
				if v == nil || v.StepKind != "choice" || f.rng.next != 2 {
					t.Fatal("missing optional die", v)
				}
				p = checkCommand(t, f, "alice", nil, checkReply(t, v, "", "add"))
			}
			a, b := ss.CharacterInstances["iska"], ss.CharacterInstances["commander"]
			_, spent := b.ResourceCurrent["reaction"]
			_, extra := a.ResourceCurrent["sneak_charge"]
			if p.Status != "completed" || f.rng.next != len(dice) || a.ResourceCurrent["ammo"].Integer() != 19 || a.ResourceCurrent["act"].Integer() != 0 ||
				spent != (name != "decline" && name != "critical") || extra && spent {
				t.Fatal(name, p.Status, f.rng.next, a.ResourceCurrent, b.ResourceCurrent)
			}
			if name == "marked" && len(a.TimedEffects) != 0 {
				t.Fatal("counterattack left the light mark on the attacker")
			}
			if reply && a.ResourceCurrent["hp"].Integer() != 3 {
				t.Fatal("missing counterattack")
			}
			if !spent && b.ResourceCurrent["hp"].Integer() >= 52 {
				t.Fatal("missing damage")
			}
			if spent && b.ResourceCurrent["hp"].Integer() != 52 {
				t.Fatal("hit branch executed after miss")
			}
		})
	}
}

func TestReplyTarget(t *testing.T) {
	base := newDiceCommandFixture(t)
	rs := loadWorkingDND(t, base)
	for _, name := range []string{"flame", "bolt", "lost", "changed", "range", "blocked", "revoked", "skip"} {
		t.Run(name, func(t *testing.T) {
			f := newDiceCommandFixture(t)
			ss, sc := f.session, f.sceneA
			f.server.mu.Lock()
			defer f.server.mu.Unlock()
			ss.AppearancePacks = base.session.AppearancePacks
			action, die := "bolt", 0
			if name == "flame" {
				action, die = "flame", 19
			}
			req := setupReplyCombat(t, f, rs, action, die, 4)
			p := checkCommand(t, f, "alice", req, nil)
			v := checkViewFor(f, p, "bob")
			in := helpReply(t, v, "accept")
			if err := validatePendingActions(ss); err != nil {
				t.Fatal(err)
			}
			raw, _ := json.Marshal(v)
			if strings.Contains(string(raw), "secret") || len(v.Help[0].Targets) != 2 || len(v.Rolls) != 1 || f.rng.next != 1 {
				t.Fatal(string(raw))
			}
			in.TargetTokenID = "secret"
			if _, err := r1Prepare(f, "bob", nil, in); err == nil {
				t.Fatal("unoffered target")
			}
			in.TargetTokenID = "other"
			other := sc.Tokens["other"]
			switch name {
			case "lost":
				delete(sc.Tokens, "other")
			case "changed":
				other.CharacterInstanceID = "skeleton"
				sc.Tokens[other.ID] = other
			case "range":
				other.X += 900
				sc.Tokens[other.ID] = other
			case "blocked":
				r1Resource(f, "twin", "hp", 0)
			case "revoked":
				r1Resource(f, "spectator", "hp", 0)
			case "skip":
				in.ChoiceID, in.TargetTokenID = "skip", ""
			}
			sc.rebuildRuntime()
			rebuildCharacterReferences(ss)
			p = checkCommand(t, f, "bob", nil, in)
			hit := name == "flame" || name == "bolt"
			_, spent := ss.CharacterInstances["spectator"].ResourceCurrent["reaction"]
			_, twinSpent := ss.CharacterInstances["twin"].ResourceCurrent["reaction"]
			if spent != hit || twinSpent || p.Status != "completed" || (f.rng.next == 2) != hit || len(p.Rolls) != 1 || action == "bolt" && ss.CharacterInstances["mira"].ResourceCurrent["slots"].Integer() != 1 {
				t.Fatal(name, spent, p.Status, f.rng.next, p.Rolls)
			}
			if hit && (ss.CharacterInstances["twin"].ResourceCurrent["hp"].Integer() != 34 || !slices.ContainsFunc(ss.ActionHistory, func(e actionJournalEntry) bool {
				return e.ActionID == "return_ray" && e.Target.CharacterID == "twin" && e.UserID == "bob"
			})) {
				t.Fatal("wrong target, author or damage")
			}
		})
	}
}

func TestReplyAtCombatBoundary(t *testing.T) {
	f := newDiceCommandFixture(t)
	s, ss, sc := f.server, f.session, f.sceneA
	s.mu.Lock()
	defer s.mu.Unlock()
	r1Install(t, f, loadWorkingDND(t, f), "mira", "spectator")
	placeConditionToken(f, "victim", "spectator", "bob", 54, 60)
	moving := placeConditionToken(f, "other", "skeleton", "gm", 1058, 60)
	setupConditionMap(f)
	now := time.Now()
	goal := npcDestination{Point: geom.ScenePoint{X: -1000, Y: 60}, Speed: 100}
	if err := s.assignNPC(ss, sc, moving.ID, goal, nil, now.Add(-10*time.Second)); err != nil {
		t.Fatal(err)
	}
	// Only the pose at combat start is in range. Both the saved anchor and
	// the projected position two seconds later would exclude this target.
	if sc.Tokens[moving.ID].X < 1000 || sc.tokenAt(moving.ID, now).X != 58 || sc.tokenAt(moving.ID, now.Add(2*time.Second)).X > -100 {
		t.Fatal("expected a moving candidate", sc.tokenAt(moving.ID, now))
	}
	sc.Initiative.Entries = []maptools.InitiativeEntry{{TokenID: "token-a", Score: 20}, {TokenID: "victim", Score: 10}}
	ss.CombatSettings.ActionRollMode = "automatic"
	s.command(ss, dndPeer(ss, sc, "gm", "token-a"), Command{Type: "initiativeUpdate", SceneID: sc.ID, Client: "start", Seq: 1, at: now,
		InitiativeCommand: &maptools.InitiativeCommand{Operation: "start"}})
	if ss.CombatSceneID != sc.ID || sc.Tokens[moving.ID].X != 58 || sc.tokenAt(moving.ID, now.Add(2*time.Second)).X != 58 {
		t.Fatal("combat did not freeze the event pose", sc.Tokens[moving.ID], ss.Receipts)
	}
	f.rng.values = []int{0, 3}
	request := &ActionExecutionRequest{ActionID: "bolt", ModeID: "use", CharacterID: "mira", ActorTokenID: "token-a", TargetTokenID: "victim", Target: &ActionInstanceRef{CharacterID: "spectator"}}
	p := checkCommand(t, f, "alice", request, nil)
	view := checkViewFor(f, p, "bob")
	answer := helpReply(t, view, "accept")
	if !slices.ContainsFunc(view.Help[0].Targets, func(v replyTargetView) bool { return v.TokenID == moving.ID }) {
		t.Fatal("candidate at contact missing", view.Help)
	}
	answer.TargetTokenID = moving.ID
	if p = checkCommand(t, f, "bob", nil, answer); p.Status != "completed" || f.rng.next != 2 || !slices.ContainsFunc(ss.ActionHistory, func(e actionJournalEntry) bool {
		return e.ActionID == "return_ray" && e.Target.CharacterID == moving.CharacterInstanceID
	}) {
		t.Fatal("reply was not executed at contact", p.Status, f.rng.next)
	}
}

func TestReplyReplay(t *testing.T) {
	for _, scenario := range []string{"original", "item", "lost source", "lost owner", "empty"} {
		t.Run(scenario, func(t *testing.T) {
			f := newDiceCommandFixture(t)
			s, ss := f.server, f.session
			s.mu.Lock()
			defer s.mu.Unlock()
			rs := loadWorkingDND(t, f, func(src string) string {
				if scenario == "original" {
					return src
				}
				// Same action, a smaller die and an equipped grant.
				src = editDND(t, src, "action", "return_ray", func(body map[string]any) {
					body["description"] = strings.Replace(body["description"].(string), "Луч наносит 1к8", "Луч наносит 1к6", 1)
					dndStep(t, body, "damage")["formula"] = "1d6"
				})
				return editDND(t, src, "preset", "spectator", func(body map[string]any) {
					actions := body["actions"].([]any)
					i := slices.Index(actions, any("action.return_ray"))
					if i < 0 {
						t.Fatal("missing return_ray grant")
					}
					body["actions"] = slices.Delete(actions, i, i+1)
					items, _ := body["inventory"].([]any)
					body["inventory"] = append(items, map[string]any{"id": "lens", "object": "object.lens", "equipped": true})
				}) + `
[object.lens]
name="Линза"
actions=["action.return_ray"]`
			})
			req := setupReplyCombat(t, f, rs, "bolt", 0, 3)
			cmd := dndActionCommand(ss, f.sceneA, "spell", 1, req)
			s.command(ss, dndPeer(ss, f.sceneA, "alice", "token-a"), cmd)
			p := ss.PendingActions[ss.battle.Open]
			if p == nil || p.Help == nil || !p.Help.Final || len(p.Rolls) != 1 || p.Results["hit_roll"].Text != "false" || f.rng.next != 1 {
				t.Fatal("missing paid miss", ss.Receipts)
			}
			answer := helpReply(t, checkViewFor(f, p, "bob"), "accept")
			answer.TargetTokenID = "other"
			s.dirty = true
			if err := s.saveLocked(); err != nil {
				t.Fatal(err)
			}
			l := testServer(t, f.root)
			l.mu.Lock()
			defer l.mu.Unlock()
			l.rollService = s.rollService
			live := l.sessions[ss.ID]
			f.server, f.session, f.sceneA = l, live, live.Scenes[p.SceneID]
			after := live.PendingActions[p.ID]
			if after == nil || after.Check.Deadline.UnixMilli() != p.Check.Deadline.UnixMilli() || helpReply(t, checkViewFor(f, after, "bob"), "accept").RequestID != answer.RequestID {
				t.Fatal("lost response on reload")
			}
			if scenario == "lost source" {
				reg, _ := rollRegistry(live)
				c := ownCharacterInventory(live.CharacterInstances["spectator"], reg)
				i := slices.IndexFunc(c.Inventory, func(item InventoryItem) bool { return item.ID == "lens" })
				if i < 0 || !c.Inventory[i].Equipped {
					t.Fatal("missing equipped lens")
				}
				c.Inventory[i].Equipped = false
				live.CharacterInstances[c.ID] = c
			}
			if scenario == "empty" {
				r1Resource(f, "spectator", "reaction", 0)
			}
			if scenario == "lost owner" {
				token := f.sceneA.Tokens["victim"]
				token.OwnerIDs = []string{"alice"}
				f.sceneA.Tokens[token.ID] = token
				if _, err := r1Prepare(f, "bob", nil, answer); err == nil {
					t.Fatal("former owner")
				}
				l.expireSessionActions(live, time.Now())
			} else {
				bob := dndPeer(live, f.sceneA, "bob", "victim")
				c := dndActionCommand(live, f.sceneA, "answer", 1, nil)
				c.ActionStep = answer
				l.command(live, bob, c)
				count := len(live.ActionHistory)
				l.command(live, bob, c)
				wantError := ""
				if scenario == "lost source" || scenario == "empty" {
					wantError = errActionProgressGone.Error()
				}
				if receipt := live.Receipts["bob:answer"]; receipt.Error != wantError || receipt.Seq != 1 || count != len(live.ActionHistory) {
					t.Fatal("replayed response", receipt)
				}
			}
			calls := 0
			for _, entry := range live.ActionHistory {
				if entry.ActionID == "return_ray" {
					calls++
					if entry.Roll == nil || scenario == "item" && (entry.SourceID != "lens" || entry.Roll.Dice[0].Sides != 6) {
						t.Fatal("wrong variant")
					}
				}
			}
			allowed := scenario == "original" || scenario == "item"
			if (calls == 1) != allowed || f.rng.next != 1+calls || len(live.PendingActions) != 0 || live.battle.Open != "" || live.CharacterInstances["mira"].ResourceCurrent["slots"].Integer() != 1 {
				t.Fatal(scenario, calls, f.rng.next, live.Receipts)
			}
			if err := validateActionJournal(live); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestReplyAfterHit(t *testing.T) {
	f := newDiceCommandFixture(t)
	ss := f.session
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	rs := loadWorkingDND(t, f, func(src string) string {
		return editDND(t, src, "action", "return_ray", func(body map[string]any) {
			body["reaction"].(map[string]any)["when"] = "failure"
		})
	})
	req := setupReplyCombat(t, f, rs, "bolt", 12, 4, 0, 1, 2, 3)
	p := checkCommand(t, f, "alice", req, nil)
	if p.Help == nil || !p.Help.Final || p.Results["hit_roll"].Text != "true" || f.rng.next != 1 {
		t.Fatal("missing committed hit")
	}
	step := helpReply(t, checkViewFor(f, p, "bob"), "accept")
	step.TargetTokenID = "other"
	p = checkCommand(t, f, "bob", nil, step)
	if p.Status != "completed" || f.rng.next != 6 || len(p.Rolls) != 2 || p.Rolls[0].Total != "18" || p.Rolls[1].Total != "10" ||
		ss.CharacterInstances["mira"].ResourceCurrent["slots"].Integer() != 1 || ss.CharacterInstances["spectator"].ResourceCurrent["hp"].Integer() != 29 ||
		ss.CharacterInstances["twin"].ResourceCurrent["hp"].Integer() != 34 {
		t.Fatal("original damage and reply must both stand", p.Status, f.rng.next, p.Rolls)
	}
}

func TestReplyFixedPrice(t *testing.T) {
	f := newDiceCommandFixture(t)
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	rs := loadWorkingDND(t, f, func(src string) string {
		return editDND(t, src, "stat", "reaction", func(body map[string]any) {
			body["default"] = map[string]any{"formula": "if(stat.reactive, 0, 2)"}
			body["cost_multiplier"] = map[string]any{"formula": "2"}
		})
	})
	req := setupReplyCombat(t, f, rs, "bolt", 0, 4)
	bob := dndPeer(f.session, f.sceneA, "bob", "victim")
	f.server.sendActionTargets(f.session, bob, Command{SceneID: f.sceneA.ID, Action: &ActionExecutionRequest{
		CharacterID: "spectator", ActorTokenID: "victim", ActionID: "return_ray",
	}})
	if msg := (<-bob.out).(map[string]any); msg["error"] != errReactionOnly.Error() || msg["targets"] != nil {
		t.Fatal("standalone picker disclosed reply candidates", msg)
	}
	p := checkCommand(t, f, "alice", req, nil)
	v := checkViewFor(f, p, "bob")
	in := helpReply(t, v, "accept")
	in.TargetTokenID = "other"
	p = checkCommand(t, f, "bob", nil, in)
	if got := f.session.CharacterInstances["spectator"].ResourceCurrent["reaction"].Integer(); v.Help[0].Price.Amount != "1" || got != 1 || p.Status != "completed" || f.rng.next != 2 {
		t.Fatalf("quoted %s, remaining %d of 2, rolls %d", v.Help[0].Price.Amount, got, f.rng.next)
	}
	if !slices.ContainsFunc(f.session.ActionHistory, func(e actionJournalEntry) bool {
		return e.ActionID == "return_ray" && e.Trace != nil && slices.ContainsFunc(e.Trace.Steps, func(step ActionTraceStep) bool {
			return step.Name == "cost: stat.reaction.current" && step.Before == "2" && step.Result == "1"
		})
	}) {
		t.Fatal("GM trace missing the fixed reply payment")
	}
}
