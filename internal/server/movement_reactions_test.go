package server

import (
	"math"
	"strings"
	"testing"
	"time"

	geom "planar/internal/geometry"
	"planar/internal/maptools"
)

func exitScene(t *testing.T, mover, guard string, edits ...func(string) string) diceCommandFixture {
	t.Helper()
	f := newDiceCommandFixture(t)
	f.server.mu.Lock()
	t.Cleanup(f.server.mu.Unlock)
	r1Install(t, f, loadWorkingDND(t, f, edits...), mover, guard)
	sc := f.sceneA
	a, g := sc.Tokens["token-a"], sc.Tokens["victim"]
	a.X, a.Y, a.Size = 50, 50, 1
	g.X, g.Y, g.Size, g.OwnerIDs = 46, 50, 1, nil
	a.Name, g.Name = f.session.CharacterInstances[mover].Name, f.session.CharacterInstances[guard].Name
	sc.Tokens[a.ID], sc.Tokens[g.ID] = a, g
	sc.rebuildRuntime()
	dndStartCombat(t, f)
	return f
}

func exitMove(ss *Session, sc *Scene, seq uint64, x float64) Command {
	a := sc.Tokens["token-a"]
	cmd := movementCommand(sc, a, seq, x, a.Y)
	cmd.CombatMove.Turn = combatMovementTurn(sc)
	cmd.BattleContext = ss.combatContext()
	return cmd
}

func exitAnswer(ss *Session, sc *Scene, seq uint64, choice string) Command {
	m := sc.Maneuver
	answer := &maneuverAnswer{ID: m.ID, Version: m.Version, Step: m.step(), Choice: choice}
	if f := m.Wait.Reaction; f.Progress != nil {
		p := f.Progress
		answer.Input = &actionStepRequest{ExecutionID: p.ID, Version: p.Version, StepID: activeActionProgress(p).StepID}
	}
	return Command{Type: "maneuverAnswer", Client: "answer", Seq: seq, SceneID: sc.ID, BattleContext: ss.combatContext(), ManeuverAnswer: answer}
}

func TestMovementExit(t *testing.T) {
	for _, scenario := range []string{"manual_roll", "manual_hit", "split", "decline", "timeout", "lost", "disengage", "hidden", "automatic", "manual_policy", "blocked", "rollback", "spent", "revoked"} {
		t.Run(scenario, func(t *testing.T) {
			guard := "goblin"
			if scenario == "manual_roll" {
				guard = "marilith"
			}
			f := exitScene(t, "radan", guard)
			s, ss, sc := f.server, f.session, f.sceneA
			player := dndPeer(ss, sc, "alice", "token-a")
			gm := dndPeer(ss, sc, "gm", "victim")
			f.rng.values = []int{0}
			charge := "reaction"
			if guard == "marilith" {
				charge = "reactive_charge"
			}
			switch scenario {
			case "manual_hit":
				f.rng.values = []int{18, 3}
				fallthrough
			case "manual_roll":
				ss.CombatSettings.ActionRollMode = "manual"
			case "split":
				s.command(ss, player, exitMove(ss, sc, 1, 51))
				if sc.Maneuver != nil || sc.Tokens["token-a"].X != 51 {
					t.Fatal("arrival at boundary is not departure")
				}
			case "hidden":
				g := sc.Tokens["victim"]
				g.Hidden = true
				sc.Tokens[g.ID] = g
				sc.rebuildRuntime()
			case "automatic", "manual_policy":
				mode := "auto"
				if scenario == "manual_policy" {
					mode = "manual"
				}
				s.command(ss, gm, Command{Type: "characterReactionSet", SceneID: sc.ID, Client: "mode", Seq: 1, CharacterID: guard, ReactionPolicy: &reactionPolicyEdit{ActionSource: ActionSource{ActionID: "opportunity_blade", SourceID: "scimitar_one"}, TokenID: "victim", Mode: mode}})
				if err := ss.Receipts["gm:mode"].Error; err != "" {
					t.Fatal(err)
				}
			case "blocked":
				r1Resource(f, "radan", "hp", 1)
				f.rng.values = []int{18, 3}
			case "disengage":
				s.command(ss, player, dndActionCommand(ss, sc, "disengage", 1, &ActionExecutionRequest{ActorTokenID: "token-a", CharacterID: "radan", ActionID: "common.disengage", ModeID: "use"}))
				if err := ss.Receipts["alice:disengage"].Error; err != "" {
					t.Fatal(err)
				}
			}
			seq := uint64(1)
			if scenario == "split" {
				seq++
			}
			move := exitMove(ss, sc, seq, 55)
			risk := previewExit(ss, sc, player, maneuverPath(sc.Tokens["token-a"], move))
			visible := scenario != "hidden" && scenario != "disengage" && scenario != "manual_policy"
			if (risk != nil) != visible || risk != nil && risk.TokenID != "victim" || sc.Maneuver != nil || f.rng.next != 0 {
				t.Fatal("preview", risk)
			}
			s.command(ss, player, move)
			s.command(ss, player, move)
			if err := ss.Receipts["alice:movement"].Error; err != "" {
				t.Fatal(err)
			}
			if scenario == "manual_policy" || scenario == "disengage" || scenario == "automatic" {
				expected := 0
				if scenario == "automatic" {
					expected = 1
				}
				if sc.Maneuver != nil || sc.Tokens["token-a"].X != 55 || f.rng.next != expected {
					t.Fatal("unexpected pause/roll", sc.Tokens["token-a"].X, f.rng.next)
				}
				return
			}
			m := sc.Maneuver
			if m == nil || m.Wait == nil || m.Wait.Event.Reason != "before_exit" || sc.Tokens["token-a"].X != 51 || f.rng.next != 0 {
				t.Fatal("expected offer at five feet", sc.Tokens["token-a"].X, ss.Receipts["alice:movement"].Error)
			}
			if v := projectManeuver(ss, sc, player, nil); v == nil || v.Step != "waiting" || v.Name != "" || v.ID != "" || v.Responder != "" || v.CanAnswer {
				t.Fatal("leaked offer", v)
			}
			if v := projectManeuver(ss, sc, gm, nil); v == nil || !v.CanAnswer || v.Obsolete || len(v.Costs) != 1 || v.Costs[0].StatID != charge {
				t.Fatal("owner projection", v)
			}
			cmd := exitAnswer(ss, sc, 1, "accept")
			s.command(ss, player, cmd)
			if sc.Maneuver != m || f.rng.next != 0 {
				t.Fatal("foreign answer accepted")
			}
			if scenario == "spent" {
				r1Resource(f, guard, charge, 0)
				view := projectManeuver(ss, sc, gm, nil)
				if view == nil || !view.Obsolete {
					t.Fatal("spent reaction still offered")
				}
			}
			if scenario == "revoked" {
				guard := sc.Tokens["victim"]
				guard.OwnerIDs = []string{"bob"}
				sc.Tokens[guard.ID] = guard
			}
			if scenario == "lost" {
				reg, _ := rollRegistry(ss)
				c := ownCharacterInventory(ss.CharacterInstances[guard], reg)
				for i := range c.Inventory {
					c.Inventory[i].Equipped = false
				}
				ss.CharacterInstances[guard] = c
			}
			if scenario == "rollback" {
				if err := setWriteFailure(f.root, true); err != nil {
					t.Fatal(err)
				}
				f.rng.values = []int{18, 3}
				s.command(ss, gm, cmd)
				if err := setWriteFailure(f.root, false); err != nil {
					t.Fatal(err)
				}
				_, paid := ss.CharacterInstances[guard].ResourceCurrent[charge]
				_, hurt := ss.CharacterInstances["radan"].ResourceCurrent["hp"]
				if paid || hurt || sc.Maneuver == nil || sc.Tokens["token-a"].X != 51 || len(ss.ActionHistory) != 0 {
					t.Fatal("partial reaction after failed save", paid, hurt, len(ss.ActionHistory))
				}
				return
			}
			if scenario == "decline" {
				cmd.ManeuverAnswer.Choice = "decline"
			}
			if scenario == "timeout" {
				s.expireCombatManeuver(ss, m.Wait.Reaction.Deadline.Add(time.Second))
			} else {
				s.command(ss, gm, cmd)
				s.command(ss, gm, cmd)
				if err := ss.Receipts["gm:answer"].Error; err != "" {
					t.Fatal(err)
				}
			}
			if scenario == "manual_roll" || scenario == "manual_hit" {
				if sc.Maneuver == nil || sc.Maneuver.Wait.Reaction.Progress == nil || f.rng.next != 0 {
					t.Fatal("missing manual roll")
				}
				s = testServer(t, f.root)
				s.mu.Lock()
				defer s.mu.Unlock()
				s.rollService = f.server.rollService
				ss = s.sessions[ss.ID]
				sc = ss.Scenes[sc.ID]
				gm = dndPeer(ss, sc, "gm", "victim")
				s.command(ss, gm, cmd)
				if v := projectManeuver(ss, sc, gm, nil); v == nil || v.Progress == nil || !v.Progress.CanContinue || len(v.Progress.Payment) != 1 {
					t.Fatal("missing paid progress after reload", v)
				}
				roll := exitAnswer(ss, sc, 2, "")
				s.command(ss, gm, roll)
				s.command(ss, gm, roll)
			}
			want := 1
			if scenario == "manual_hit" {
				if sc.Maneuver == nil || f.rng.next != 1 {
					t.Fatal("damage needs a separate roll", f.rng.next)
				}
				dmg := exitAnswer(ss, sc, 3, "")
				s.command(ss, gm, dmg)
				s.command(ss, gm, dmg)
				want = 2
			}
			if scenario == "decline" || scenario == "timeout" || scenario == "lost" || scenario == "spent" || scenario == "revoked" {
				want = 0
			}
			x := 55.
			if scenario == "blocked" {
				want = 2
				x = 51
			}
			_, spent := ss.CharacterInstances[guard].ResourceCurrent[charge]
			if sc.Maneuver != nil || sc.Tokens["token-a"].X != x || f.rng.next != want || spent != (want != 0 || scenario == "spent") {
				t.Fatal("unexpected end", sc.Tokens["token-a"].X, sc.Maneuver != nil, f.rng.next, spent, ss.Receipts["gm:answer"].Error)
			}
			if x == 55 && math.Abs(float64(ss.CharacterInstances["radan"].ResourceCurrent["movement"].Integer()-7620)) > 1 {
				t.Fatal("movement charged twice")
			}
		})
	}
}

func TestMovementExitPlayerTarget(t *testing.T) {
	f := exitScene(t, "goblin", "radan")
	mover := f.sceneA.Tokens["token-a"]
	mover.OwnerIDs = nil
	f.sceneA.Tokens[mover.ID] = mover
	ss, sc := f.session, f.sceneA
	g := sc.Tokens["victim"]
	g.OwnerIDs = []string{"bob"}
	sc.Tokens[g.ID] = g
	sc.rebuildRuntime()
	p := dndPeer(ss, sc, "gm", "token-a")
	f.server.command(ss, p, exitMove(ss, sc, 1, 55))
	if sc.Maneuver == nil || sc.Maneuver.Wait.Responder != "bob" {
		t.Fatal("player response not addressed")
	}
	f.rng.values = []int{17, 1}
	f.server.command(ss, dndPeer(ss, sc, "bob", "victim"), exitAnswer(ss, sc, 1, "accept"))
	if sc.Maneuver != nil || f.rng.next != 2 || ss.CharacterInstances["goblin"].ResourceCurrent["hp"].Integer() != 5 || sc.Tokens["token-a"].X != 55 {
		t.Fatal("target or price", f.rng.next, ss.Receipts["bob:answer"].Error)
	}
}

func TestMovementExitContacts(t *testing.T) {
	for _, scenario := range []string{"through", "same_boundary", "ram"} {
		t.Run(scenario, func(t *testing.T) {
			f := exitScene(t, "radan", "goblin", func(src string) string { return src + movementHazardRule })
			s, ss, sc := f.server, f.session, f.sceneA
			r1Resource(f, "radan", "hp", 10)
			a := sc.Tokens["token-a"]
			b := effectClockBatch{ss: ss, clockTime: time.Now()}
			add := func(id string, radius float64, targets, continuation string) {
				t.Helper()
				if err := b.createManualArea(sc, &manualAreaRequest{EffectID: "control_hazard", FloorID: a.FloorID, AnchorTokenID: id, RadiusMeters: radius, Color: "#e2a36e", Visible: true, DurationMS: -1, Aura: &auraRule{Trigger: "enter", Combat: "auto", Targets: targets, Continuation: continuation}}, a.FloorID, b.clockTime); err != nil {
					t.Fatal(err)
				}
			}
			place := func(id string, x float64) {
				token := sc.Tokens["victim"]
				token.ID, token.CharacterInstanceID, token.X = id, id, x
				sc.Tokens[id] = token
				sc.rebuildRuntime()
				rebuildCharacterReferences(ss)
			}
			if scenario == "ram" {
				g := sc.Tokens["victim"]
				g.X = 25
				sc.Tokens[g.ID] = g
				place("skeleton", 53)
				place("bandit", 54)
				add(a.ID, .3048, "npc", "stop")
			} else {
				place("bandit", 52.5)
				place("skeleton", 54)
				add("bandit", .6096, "players", "")
				if scenario == "same_boundary" {
					add("skeleton", .9144, "players", "")
				} else {
					add("skeleton", .3048, "players", "")
				}
			}
			move := exitMove(ss, sc, 1, 55)
			p := dndPeer(ss, sc, "alice", a.ID)
			s.command(ss, p, move)
			if err := ss.Receipts["alice:movement"].Error; err != "" {
				t.Fatal(err)
			}
			if scenario == "ram" {
				_, first := ss.CharacterInstances["skeleton"].ResourceCurrent["hp"]
				_, last := ss.CharacterInstances["bandit"].ResourceCurrent["hp"]
				if sc.Maneuver != nil || !first || last || sc.Tokens[a.ID].X != 52 {
					t.Fatal("first contact", sc.Tokens[a.ID].X, first, last)
				}
				return
			}
			hp := func() int64 { return ss.CharacterInstances["radan"].ResourceCurrent["hp"].Integer() }
			if sc.Maneuver == nil || sc.Tokens[a.ID].X != 51 || hp() != 9 || sc.Maneuver.Paid != 305 || sc.Areas[1].Aura.Contacts["radan"].Inside {
				t.Fatal("premature contact", hp(), sc.Tokens[a.ID].X)
			}
			ans := exitAnswer(ss, sc, 1, "decline")
			gm := dndPeer(ss, sc, "gm", "victim")
			s.command(ss, gm, ans)
			s.command(ss, gm, ans)
			if sc.Maneuver != nil || sc.Tokens[a.ID].X != 55 || hp() != 8 || ss.CharacterInstances["radan"].ResourceCurrent["movement"].Integer() != 7620 {
				t.Fatal("resumed contacts", hp(), sc.Tokens[a.ID].X, ss.Receipts["gm:answer"].Error)
			}
		})
	}
}

func TestMovementExitStaticArea(t *testing.T) {
	for _, guard := range []string{"skeleton", "goblin"} {
		t.Run(guard, func(t *testing.T) {
			f := exitScene(t, "radan", guard, func(src string) string { return src + movementHazardRule })
			s, ss, sc := f.server, f.session, f.sceneA
			if guard == "skeleton" {
				// The equipped shortsword inherits the ruleset's ask policy.
				// Exercise entry without a pause by selecting manual explicitly.
				gm := dndPeer(ss, sc, "gm", "victim")
				s.command(ss, gm, Command{Type: "characterReactionSet", SceneID: sc.ID, Client: "area-mode", Seq: 1, CharacterID: guard,
					ReactionPolicy: &reactionPolicyEdit{ActionSource: ActionSource{ActionID: "opportunity_blade", SourceID: "shortsword_one"}, TokenID: "victim", Mode: "manual"}})
				if err := ss.Receipts["gm:area-mode"].Error; err != "" {
					t.Fatal(err)
				}
			}
			r1Resource(f, "radan", "hp", 10)
			a := sc.Tokens["token-a"]
			b := effectClockBatch{ss: ss, clockTime: time.Now()}
			if err := b.createManualArea(sc, &manualAreaRequest{
				EffectID: "control_hazard", FloorID: a.FloorID, Center: geom.ScenePoint{X: 55, Y: 50},
				RadiusMeters: .5, Color: "#e2a36e", Visible: true, DurationMS: -1, TickAt: "immediate",
			}, a.FloorID, b.clockTime); err != nil {
				t.Fatal(err)
			}
			player := dndPeer(ss, sc, "alice", a.ID)
			s.command(ss, player, exitMove(ss, sc, 1, 55))
			if guard == "goblin" {
				if sc.Maneuver == nil || ss.CharacterInstances["radan"].ResourceCurrent["hp"].Integer() != 10 {
					t.Fatal("premature contact or missing pause")
				}
				cmd := exitAnswer(ss, sc, 1, "decline")
				gm := dndPeer(ss, sc, "gm", "victim")
				s.command(ss, gm, cmd)
				s.command(ss, gm, cmd)
			}
			c := ss.CharacterInstances["radan"]
			if sc.Maneuver != nil || sc.Tokens[a.ID].X != 55 || c.ResourceCurrent["hp"].Integer() != 9 || len(c.TimedEffects) != 1 {
				t.Fatal("entry at destination", sc.Tokens[a.ID].X, c.ResourceCurrent, len(c.TimedEffects))
			}
		})
	}
}

func TestMovementExitCauses(t *testing.T) {
	for _, action := range []string{"ward_step", "ward_push", "whispers_retreat", "whispers_blocked"} {
		t.Run(action, func(t *testing.T) {
			walk := strings.HasPrefix(action, "whispers")
			actor := "ward_mage"
			if walk {
				actor = "radan"
			}
			f := exitScene(t, actor, "goblin")
			s, ss, sc := f.server, f.session, f.sceneA
			a := sc.Tokens["token-a"]
			player := dndPeer(ss, sc, "alice", a.ID)
			gm := dndPeer(ss, sc, "gm", "victim")
			req := &ActionExecutionRequest{ActorTokenID: a.ID, CharacterID: actor, ActionID: action, ModeID: "use", Point: &ActionMapPoint{FloorID: a.FloorID, ScenePoint: geom.ScenePoint{X: 55, Y: 50}}}
			if walk {
				req.ActionID = "whispers_retreat"
				grant := Command{Type: "characterActionAdd", Client: "grant", Seq: 1, SceneID: sc.ID, CharacterID: actor, ActionID: req.ActionID, CombatBoundary: &combatRequest{Epoch: ss.battle.Epoch, Version: ss.battle.Version}}
				s.command(ss, gm, grant)
				if err := ss.Receipts["gm:grant"].Error; err != "" {
					t.Fatal(err)
				}
				if action == "whispers_blocked" {
					r1Resource(f, actor, "hp", 1)
				}
			} else if action == "ward_push" {
				target := a
				target.ID, target.CharacterInstanceID, target.X = "pushed", "skeleton", 51
				sc.Tokens[target.ID] = target
				sc.Initiative.Entries = append(sc.Initiative.Entries, maptools.InitiativeEntry{TokenID: target.ID, Score: 5})
				sc.rebuildRuntime()
				rebuildCharacterReferences(ss)
				req.Point = nil
				req.Target = &ActionInstanceRef{CharacterID: target.CharacterInstanceID}
				req.TargetTokenID = target.ID
			}
			cmd := dndActionCommand(ss, sc, "cause", 1, req)
			s.command(ss, player, cmd)
			s.command(ss, player, cmd)
			if err := ss.Receipts["alice:cause"].Error; err != "" {
				t.Fatal(err)
			}
			x := 55.
			if walk {
				if sc.Maneuver == nil || sc.Tokens[a.ID].X != 51 {
					t.Fatal("walk did not provoke", sc.Tokens[a.ID].X)
				}
				view := projectManeuver(ss, sc, player, nil)
				if view == nil || view.Step != "waiting" || view.Deadline <= view.ServerTime || view.ID != "" || view.Responder != "" || view.CanAnswer {
					t.Fatalf("expected anonymous timed wait for walk: %+v", view)
				}
				if _, ok := ss.CharacterInstances[actor].ResourceCurrent["reaction"]; !ok {
					t.Fatal("missing movement fee")
				}
				answer := "decline"
				if action == "whispers_blocked" {
					answer = "accept"
					f.rng.values = []int{18, 3}
					x = 51
				}
				s.command(ss, gm, exitAnswer(ss, sc, 1, answer))
				if err := ss.Receipts["gm:answer"].Error; err != "" {
					t.Fatal(err)
				}
			} else if action == "ward_push" {
				x = 50
				if sc.Tokens["pushed"].X != 61 {
					t.Fatal("push stopped", sc.Tokens["pushed"].X)
				}
			}
			if sc.Maneuver != nil || sc.Tokens[a.ID].X != x {
				t.Fatal("unexpected pause", sc.Tokens[a.ID].X)
			}
		})
	}
}

func TestMovementExitParry(t *testing.T) {
	for _, timeout := range []bool{false, true} {
		t.Run(map[bool]string{true: "timeout", false: "accept"}[timeout], func(t *testing.T) {

			f := exitScene(t, "marilith", "radan", func(src string) string {
				return editDND(t, src, "action", "opportunity_blade", func(body map[string]any) {
					body["reaction"].(map[string]any)["targets"] = "all"
				})
			})
			ss, sc := f.session, f.sceneA
			g := sc.Tokens["victim"]
			g.OwnerIDs = []string{"bob"}
			sc.Tokens[g.ID] = g
			sc.rebuildRuntime()

			s := f.server
			player := dndPeer(ss, sc, "alice", "token-a")
			responder := dndPeer(ss, sc, "bob", "victim")
			f.rng.values = []int{13, 2}
			s.command(ss, player, exitMove(ss, sc, 1, 55))
			if sc.Maneuver == nil {
				t.Fatal("missing melee response")
			}
			s.command(ss, responder, exitAnswer(ss, sc, 1, "accept"))
			view := projectManeuver(ss, sc, player, nil)
			if view == nil || view.Progress == nil || len(view.Progress.Help) != 1 || view.Progress.Help[0].Bonus != -5 || f.rng.next != 1 {
				t.Fatal("missing parry", view, f.rng.next, ss.Receipts["bob:answer"].Error)
			}
			answer := exitAnswer(ss, sc, 2, "")
			answer.ManeuverAnswer.Input = helpReply(t, view.Progress, "accept")
			s.command(ss, responder, answer)
			if sc.Maneuver == nil || ss.Receipts["bob:answer"].Error == "" {
				t.Fatal("foreign parry")
			}
			if timeout {
				deadline := activeActionProgress(sc.Maneuver.Wait.Reaction.Progress).answerDeadline()
				s.expireCombatManeuver(ss, deadline.Add(time.Millisecond))
			} else {
				answer.Seq = 1
				s.command(ss, player, answer)
				s.command(ss, player, answer)
			}
			_, spent := ss.CharacterInstances["marilith"].ResourceCurrent["reactive_charge"]
			_, paid := ss.CharacterInstances["radan"].ResourceCurrent["reaction"]
			want := 1
			if timeout {
				want = 2
			}
			if sc.Maneuver != nil || spent == timeout || !paid || f.rng.next != want || sc.Tokens["token-a"].X != 55 {
				t.Fatal("parry payments", spent, paid, f.rng.next, ss.Receipts["alice:answer"].Error)
			}
		})
	}
}
