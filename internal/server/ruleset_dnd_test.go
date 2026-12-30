package server

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	defs "planar/internal/definition"
	"planar/internal/maptools"
	"planar/internal/portable"
)

const workingDNDPath = "examples/definitions/ATLAS-DnD-2024-v3.toml"

func workingDNDEntries(t testing.TB) map[string][]byte {
	t.Helper()
	files := map[string][]byte{filepath.Base(workingDNDPath): []byte(r1Read(t, workingDNDPath))}
	for _, name := range []string{
		"atlas-appearance-medieval-bandit.json",
		"atlas-appearance-medieval-citizen.json",
		"atlas-appearance-medieval-clergy.json",
		"atlas-appearance-medieval-guard.json",
		"atlas-appearance-medieval-undead-v1.1.0.json",
	} {
		files["appearance/"+name] = []byte(r1Read(t, filepath.Join("appearance dlc", name)))
	}
	return files
}

func importWorkingDND(t testing.TB, f diceCommandFixture, files map[string][]byte) (RulesetSnapshot, error) {
	t.Helper()
	a, err := plainArchive(t, files)
	if err != nil {
		return RulesetSnapshot{}, err
	}
	base := &Session{RegistryRevision: 1, CharacterRevision: 1, Ruleset: RulesetSnapshot{Registry: emptyRulesetRegistry()}}
	result, err := buildPortableImportCandidate(context.Background(), base, a, portable.ImportOptions{Mode: "replace"}, f.root, nil, nil, true)
	if err != nil {
		return RulesetSnapshot{}, err
	}
	f.session.AppearancePacks = result.AppearancePacks
	return result.Ruleset, nil
}

// Each r1Install call seeds fresh heroes and creates independent presets.
func loadWorkingDND(t testing.TB, f diceCommandFixture, edit ...func(string) string) RulesetSnapshot {
	t.Helper()
	files := workingDNDEntries(t)
	name := filepath.Base(workingDNDPath)
	for _, apply := range edit {
		files[name] = []byte(apply(string(files[name])))
	}
	rs, err := importWorkingDND(t, f, files)
	if err != nil {
		t.Fatal(err)
	}
	return rs
}

func dndPeer(ss *Session, scene *Scene, who, token string) *peer {
	return &peer{session: ss.ID, member: ss.Members[who], sceneID: scene.ID, activeTokenID: token,
		floorID: scene.Tokens[token].FloorID, out: make(chan any, 64)}
}

func dndActionCommand(ss *Session, scene *Scene, id string, seq uint64, req *ActionExecutionRequest) Command {
	return Command{Type: "actionExecute", SceneID: scene.ID, Client: id, Seq: seq, Action: req,
		ActionGeneration: ss.ActionGeneration, BattleContext: ss.combatContext()}
}

func dndStartCombat(t *testing.T, f diceCommandFixture) {
	t.Helper()
	ss, scene := f.session, f.sceneA
	scene.MapTools.Calibration = maptools.MapCalibration{MetersPerUnit: .3048, CellSize: 5}
	scene.Initiative.Entries = []maptools.InitiativeEntry{{TokenID: "token-a", Score: 20}, {TokenID: "victim", Score: 10}}
	ss.CombatSettings.ActionRollMode = "automatic"
	f.server.command(ss, dndPeer(ss, scene, "gm", "token-a"), Command{Type: "initiativeUpdate", Client: "initiative", Seq: 1,
		SceneID: scene.ID, InitiativeCommand: &maptools.InitiativeCommand{Operation: "start"}})
	if ss.CombatSceneID != scene.ID || scene.Initiative.Active != "token-a" {
		t.Fatal("combat did not start", ss.Receipts)
	}
}

func dndIskaAction(t testing.TB, f diceCommandFixture, action string) {
	t.Helper()
	req := &ActionExecutionRequest{CharacterID: "iska", ActorTokenID: "token-a", ActionID: action, ModeID: "use"}
	commit, err := r1Prepare(f, "alice", req, nil)
	if err != nil {
		t.Fatal(action, err)
	}
	commit.apply(f.session)
}

func TestWorkingDNDHideAndShoot(t *testing.T) {
	f := newDiceCommandFixture(t)
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	rs := loadWorkingDND(t, f)
	for _, tc := range []struct {
		name, action string
		dice         []int
		dc, hp       int64
	}{
		{"hidden hit", "bow", []int{7, 0, 14, 0, 1}, 15, 7},
		{"hidden miss", "bow", []int{7, 0, 1}, 15, 13},
		{"failed hide", "bow", []int{6, 14, 0}, 0, 9},
		{"hidden at long range", "bow_far", []int{7, 14, 0}, 15, 9},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r1Install(t, f, rs, "iska", "skeleton")
			f.session.CombatSettings.ActionRollMode = "automatic"
			f.sceneA.MapTools.Calibration = maptools.MapCalibration{MetersPerUnit: .3048}
			if tc.action == "bow_far" {
				target := f.sceneA.Tokens["victim"]
				target.X = f.sceneA.Tokens["token-a"].X + 100
				f.sceneA.Tokens[target.ID] = target
				f.sceneA.rebuildRuntime()
			}
			f.rng.values = tc.dice
			r1Resource(f, "skeleton", "hp", 13)
			dndIskaAction(t, f, "heroes.hide")
			if dc := f.session.CharacterInstances["iska"].Materialized.Stats["hide_dc"].Integer(); dc != tc.dc {
				t.Fatalf("hide DC %d, want %d", dc, tc.dc)
			}
			req := workingWeaponRequest(weaponCase{actor: "iska", action: tc.action, item: "bow", target: "skeleton"})
			p := checkCommand(t, f, "alice", req, nil)
			dc := f.session.CharacterInstances["iska"].Materialized.Stats["hide_dc"].Integer()
			hp := f.session.CharacterInstances["skeleton"].ResourceCurrent["hp"].Integer()
			if p.Status != "completed" || f.rng.next != len(tc.dice) || dc != 0 || hp != tc.hp {
				t.Fatalf("shot %s, dice %d, hide DC %d, HP %d (want %d)", p.Status, f.rng.next, dc, hp, tc.hp)
			}
		})
	}
	t.Run("cancel damage after hidden attack", func(t *testing.T) {
		r1Install(t, f, rs, "iska", "skeleton")
		f.sceneA.MapTools.Calibration = maptools.MapCalibration{MetersPerUnit: .3048}
		f.session.CombatSettings.ActionRollMode = "manual"
		f.rng.values = []int{7, 0, 14}
		r1Resource(f, "skeleton", "hp", 13)
		dndIskaAction(t, f, "heroes.hide")
		req := workingWeaponRequest(weaponCase{actor: "iska", action: "bow", item: "bow", target: "skeleton"})
		p := checkCommand(t, f, "alice", req, nil)
		if dc := f.session.CharacterInstances["iska"].Materialized.Stats["hide_dc"].Integer(); dc != 15 {
			t.Fatal("declaring the attack spent stealth before rolling", dc)
		}
		p = checkCommand(t, f, "alice", nil, checkReply(t, checkViewFor(f, p, "alice"), "", ""))
		view := checkViewFor(f, p, "alice")
		if view == nil || view.StepKind != "roll" || view.StepName != "Урон" {
			t.Fatalf("want damage roll without a choice, got %+v", view)
		}
		cancel := checkReply(t, view, "", "")
		cancel.Cancel = true
		commit, err := r1Prepare(f, "alice", nil, cancel)
		if err != nil {
			t.Fatal(err)
		}
		commit.apply(f.session)
		dc := f.session.CharacterInstances["iska"].Materialized.Stats["hide_dc"].Integer()
		hp := f.session.CharacterInstances["skeleton"].ResourceCurrent["hp"].Integer()
		if dc != 0 || hp != 13 || f.rng.next != 3 {
			t.Fatalf("hide DC %d, target HP %d, dice %d", dc, hp, f.rng.next)
		}
	})
}

func TestWorkingDNDSneakAttackOncePerTurn(t *testing.T) {
	f := newDiceCommandFixture(t)
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	ss, scene := f.session, f.sceneA
	reg := r1Install(t, f, loadWorkingDND(t, f), "iska", "skeleton")
	ss.rebuildBoundaryRefills()
	dndStartCombat(t, f)
	r1Resource(f, "skeleton", "hp", 13)
	req := workingWeaponRequest(weaponCase{actor: "iska", action: "bow", item: "bow", target: "skeleton"})
	edge := func() {
		actor := ss.CharacterInstances["iska"]
		preset := reg.Presets[actor.PresetID]
		actor = MaterializeCharacter(actor, &preset, reg)
		ss.CharacterInstances["iska"] = WithStatOverride(actor, "edge", defs.IntegerStatValue(1))
	}
	shoot := func(values []int, wantHP int64) {
		t.Helper()
		edge()
		f.rng.values, f.rng.next = values, 0
		p := checkCommand(t, f, "alice", req, nil)
		hp := ss.CharacterInstances["skeleton"].ResourceCurrent["hp"].Integer()
		charge, spent := ss.CharacterInstances["iska"].ResourceCurrent["sneak_charge"]
		if p.Status != "completed" || f.rng.next != len(values) || hp != wantHP || !spent || charge.Integer() != 0 {
			t.Fatalf("shot %s, dice %d, HP %d (want %d), spent charge %t at %v", p.Status, f.rng.next, hp, wantHP, spent, charge)
		}
	}
	firstTurn := scene.Initiative.TurnID
	shoot([]int{14, 0, 0, 1}, 7)
	r1Resource(f, "iska", "act", 1)
	shoot([]int{14, 0, 0}, 3)

	gm := dndPeer(ss, scene, "gm", "token-a")
	for seq := uint64(2); seq <= 3; seq++ {
		step := &maptools.InitiativeCommand{Operation: "next", TokenID: scene.Initiative.Active, Round: scene.Initiative.Round, TurnID: scene.Initiative.TurnID}
		f.server.command(ss, gm, Command{Type: "initiativeUpdate", Client: "initiative", Seq: seq, SceneID: scene.ID, InitiativeCommand: step})
		if seq == 2 {
			if _, spent := ss.CharacterInstances["iska"].ResourceCurrent["sneak_charge"]; spent || scene.Initiative.Active != "victim" {
				t.Fatal("foreign turn did not reopen the sneak attack budget")
			}
			original := scene.Tokens["victim"]
			closeTarget := original
			closeTarget.X = scene.Tokens["token-a"].X + 4
			scene.Tokens[original.ID] = closeTarget
			scene.rebuildRuntime()
			edge()
			f.rng.values, f.rng.next = []int{14, 0, 0, 1}, 0
			reaction := workingWeaponRequest(weaponCase{actor: "iska", action: "opportunity_blade", item: "shortsword", target: "skeleton"})
			p := checkCommand(t, f, "alice", reaction, nil)
			current := ss.CharacterInstances["iska"].ResourceCurrent
			if _, spent := current["sneak_charge"]; p.Status != "completed" || f.rng.next != 4 || !spent ||
				current["sneak_charge"].Integer() != 0 || current["reaction"].Integer() != 0 {
				t.Fatal("off-turn sneak attack did not spend one charge and one reaction", current, f.rng.next)
			}
			scene.Tokens[original.ID] = original
			scene.rebuildRuntime()
			r1Resource(f, "skeleton", "hp", 6)
		}
	}
	if scene.Initiative.Active != "token-a" || scene.Initiative.TurnID == firstTurn {
		t.Fatal("initiative did not return to Iska", ss.Receipts)
	}
	shoot([]int{14, 0, 0, 1}, 0)
}

func TestWorkingDNDCrawlAfterRestart(t *testing.T) {
	f := newDiceCommandFixture(t)
	s, ss, scene := f.server, f.session, f.sceneA
	s.mu.Lock()
	defer s.mu.Unlock()
	r1Install(t, f, loadWorkingDND(t, f), "radan", "skeleton")
	dndStartCombat(t, f)
	p := dndPeer(ss, scene, "alice", "token-a")
	move := func(seq uint64, x float64, want int64) Command {
		t.Helper()
		cmd := movementCommand(scene, scene.Tokens["token-a"], seq, x, 60)
		s.command(ss, p, cmd)
		if got := ss.CharacterInstances["radan"].ResourceCurrent["movement"].Integer(); got != want || scene.Tokens["token-a"].X != x {
			t.Fatalf("position %v, movement %d, want %v/%d, receipt %+v", scene.Tokens["token-a"].X, got, x, want, ss.Receipts["alice:movement"])
		}
		return cmd
	}
	move(1, 55, 7620)
	req := &ActionExecutionRequest{CharacterID: "radan", ActorTokenID: "token-a", ActionID: "common.drop_prone", ModeID: "use"}
	s.command(ss, p, dndActionCommand(ss, scene, "posture", 1, req))
	if !ss.CharacterInstances["radan"].Materialized.Stats["prone"].Boolean() {
		t.Fatal("drop prone failed", ss.Receipts)
	}
	crawl := move(2, 60, 4572)

	s = testServer(t, f.root)
	ss = s.sessions[ss.ID]
	scene = ss.Scenes[scene.ID]
	p = dndPeer(ss, scene, "alice", "token-a")
	s.command(ss, p, crawl)
	if ss.CharacterInstances["radan"].ResourceCurrent["movement"].Integer() != 4572 || scene.Tokens["token-a"].X != 60 {
		t.Fatal("replayed crawl was applied")
	}
	move(3, 65, 1524)
}

func TestWorkingDNDIndependentGames(t *testing.T) {
	first, second := newDiceCommandFixture(t), newDiceCommandFixture(t)
	rs := loadWorkingDND(t, first)
	second.session.AppearancePacks = maps.Clone(first.session.AppearancePacks)
	for _, f := range []diceCommandFixture{first, second} {
		f.server.mu.Lock()
		func() {
			defer f.server.mu.Unlock()
			r1Install(t, f, rs, "bandit", "skeleton")
			dndStartCombat(t, f)
		}()
	}
	first.server.mu.Lock()
	defer first.server.mu.Unlock()
	second.server.mu.Lock()
	defer second.server.mu.Unlock()
	first.rng.values = []int{15, 3}
	ss, scene := first.session, first.sceneA
	req := workingWeaponRequest(weaponCase{actor: "bandit", action: "crossbow", item: "crossbow", target: "skeleton"})
	first.server.command(ss, dndPeer(ss, scene, "alice", "token-a"), dndActionCommand(ss, scene, "shot", 1, req))
	reg, err := rollRegistry(second.session)
	if err != nil {
		t.Fatal(err)
	}
	preset := reg.Presets["bandit"]
	other := mustEffectiveCharacter(t, second.session.CharacterInstances["bandit"], &preset, reg)
	if ss.CharacterInstances["bandit"].ResourceCurrent["ammo"].Integer() != 19 || len(ss.ActionHistory) == 0 ||
		other.Resources["ammo"].Current.Integer() != 20 ||
		len(second.session.ActionHistory) != 0 || len(second.session.PendingActions) != 0 || second.rng.next != 0 {
		t.Fatalf("first ammo %v and history %d, second ammo %v and history %d",
			ss.CharacterInstances["bandit"].ResourceCurrent["ammo"].Interface(), len(ss.ActionHistory), other.Resources["ammo"].Current.Interface(), len(second.session.ActionHistory))
	}
}

func TestWorkingDNDRise(t *testing.T) {
	base := newDiceCommandFixture(t)
	rs := loadWorkingDND(t, base)
	for _, tc := range []struct {
		name                string
		speed, before, want int64
		dash, success       bool
	}{
		{"exact", 30, 4572, 0, false, true},
		{"short", 30, 4571, 4571, false, false},
		{"odd speed", 31, 4572, 0, false, true},
		{"after dash", 30, 0, 13716, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newDiceCommandFixture(t)
			f.server.mu.Lock()
			defer f.server.mu.Unlock()
			f.session.AppearancePacks = maps.Clone(base.session.AppearancePacks)
			r1Install(t, f, rs, "radan", "skeleton")
			ss, scene := f.session, f.sceneA
			c := WithStatOverride(ss.CharacterInstances["radan"], "speed", defs.IntegerStatValue(tc.speed))
			ss.CharacterInstances["radan"] = WithStatOverride(c, "prone", defs.BooleanStatValue(true))
			dndStartCombat(t, f)
			p := dndPeer(ss, scene, "alice", "token-a")
			run := func(action string, seq uint64) Receipt {
				t.Helper()
				req := &ActionExecutionRequest{CharacterID: "radan", ActorTokenID: "token-a", ActionID: action, ModeID: "use"}
				f.server.command(ss, p, dndActionCommand(ss, scene, "rise", seq, req))
				return ss.Receipts["alice:rise"]
			}
			seq := uint64(1)
			if tc.dash {
				if got := run("common.dash", seq); got.Error != "" || ss.CharacterInstances["radan"].ResourceCurrent["movement"].Integer() != 18288 {
					t.Fatal("dash", got)
				}
				seq++
			} else {
				r1Resource(f, "radan", "movement", tc.before)
			}
			got := run("common.rise", seq)
			c = ss.CharacterInstances["radan"]
			if got.Seq != seq || (got.Error == "") != tc.success || c.Materialized.Stats["prone"].Boolean() == tc.success || c.ResourceCurrent["movement"].Integer() != tc.want {
				t.Fatalf("rise: %+v, prone %v, movement %d", got, c.Materialized.Stats["prone"], c.ResourceCurrent["movement"].Integer())
			}
			if tc.dash {
				f.server.command(ss, p, movementCommand(scene, scene.Tokens["token-a"], 1, 55, 60))
				if c := ss.CharacterInstances["radan"]; c.ResourceCurrent["movement"].Integer() != 12192 || scene.Tokens["token-a"].X != 55 {
					t.Fatal("standing movement still has the prone multiplier", ss.Receipts)
				}
			}
		})
	}
}

func TestWorkingDNDDeathSaves(t *testing.T) {
	base := newDiceCommandFixture(t)
	rs := loadWorkingDND(t, base)
	for _, tc := range []struct {
		roll, startGood, startBad, hp, good, bad, movement int64
		outcome                                            string
	}{
		{9, 0, 0, 0, 0, 1, 0, "fail"},
		{10, 0, 0, 0, 1, 0, 0, "pass"},
		{1, 0, 0, 0, 0, 2, 0, "double"},
		{20, 2, 2, 1, 0, 0, 9144, "back"},
		{10, 2, 2, 0, 3, 0, 0, "stable"},
		{9, 1, 2, 0, 1, 3, 0, "dead"},
	} {
		t.Run(tc.outcome, func(t *testing.T) {
			f := newDiceCommandFixture(t)
			f.server.mu.Lock()
			defer f.server.mu.Unlock()
			f.session.AppearancePacks = maps.Clone(base.session.AppearancePacks)
			r1Install(t, f, rs, "radan", "skeleton")
			ss, scene := f.session, f.sceneA
			r1Resource(f, "radan", "hp", 0)
			c := WithStatOverride(ss.CharacterInstances["radan"], "good", defs.IntegerStatValue(tc.startGood))
			ss.CharacterInstances["radan"] = WithStatOverride(c, "bad", defs.IntegerStatValue(tc.startBad))
			f.rng.values = []int{int(tc.roll - 1)}
			dndStartCombat(t, f)
			req := &ActionExecutionRequest{CharacterID: "radan", ActorTokenID: "token-a", ActionID: "heroes.death", ModeID: "use"}
			cmd := dndActionCommand(ss, scene, "death", 1, req)
			f.server.command(ss, dndPeer(ss, scene, "alice", "token-a"), cmd)
			count := len(ss.ActionHistory)
			f.server.command(ss, dndPeer(ss, scene, "alice", "token-a"), cmd)
			c = ss.CharacterInstances["radan"]
			if got := ss.Receipts["alice:death"]; got.Seq != 1 || got.Error != "" || count == 0 || count != len(ss.ActionHistory) || f.rng.next != 1 ||
				c.ResourceCurrent["hp"].Integer() != tc.hp || c.ResourceCurrent["movement"].Integer() != tc.movement ||
				c.ResourceCurrent["death_save"].Integer() != 0 || c.Materialized.Stats["good"].Integer() != tc.good ||
				c.Materialized.Stats["bad"].Integer() != tc.bad || !c.Materialized.Stats["prone"].Boolean() {
				t.Fatalf("death save: %+v, resources %+v, overrides %+v, rolls %d", got, c.ResourceCurrent, c.Materialized.Stats, f.rng.next)
			}
			entry := ss.ActionHistory[0]
			if len(entry.Outcomes) != 1 || entry.Outcomes[0].ID != tc.outcome || tc.outcome == "dead" && !strings.Contains(strings.Join(entry.Messages, " "), "ГМ подтверждает") {
				t.Fatalf("outcome: %+v", entry.Outcomes)
			}
		})
	}
}

func TestWorkingDNDZeroHP(t *testing.T) {
	base := newDiceCommandFixture(t)
	rs := loadWorkingDND(t, base)
	for _, tc := range []struct {
		name, actor, attack, item string
		hp, good                  int64
		dying, blocked            bool
	}{
		{"dying hero", "radan", "longsword", "longsword", 0, 0, true, false},
		{"stable hero", "radan", "longsword", "longsword", 0, 3, false, false},
		{"healed hero", "radan", "longsword", "longsword", 1, 0, false, false},
		{"downed monster", "bandit", "scimitar", "scimitar", 0, 0, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newDiceCommandFixture(t)
			f.server.mu.Lock()
			defer f.server.mu.Unlock()
			f.session.AppearancePacks = maps.Clone(base.session.AppearancePacks)
			reg := r1Install(t, f, rs, tc.actor, "skeleton")
			ss, scene := f.session, f.sceneA
			c := ss.CharacterInstances[tc.actor]
			preset := reg.Presets[c.PresetID]
			c = WithStatOverride(MaterializeCharacter(c, &preset, reg), "good", defs.IntegerStatValue(tc.good))
			ss.CharacterInstances[tc.actor] = WithStatOverride(c, "prone", defs.BooleanStatValue(true))
			r1Resource(f, tc.actor, "hp", tc.hp)
			target := scene.Tokens["victim"]
			target.X = 60
			scene.Tokens[target.ID] = target
			scene.rebuildRuntime()
			dndStartCombat(t, f)
			p := dndPeer(ss, scene, "alice", "token-a")
			state := mustEffectiveCharacter(t, ss.CharacterInstances[tc.actor], &preset, reg)
			if state.StatValues["stat.hp.dying"] != tc.dying || state.Stats["defeated"].Boolean() != tc.blocked {
				t.Fatal("wrong combat status", state.StatValues["stat.hp.dying"], state.Stats["defeated"])
			}
			if !tc.dying {
				death := &ActionExecutionRequest{CharacterID: tc.actor, ActorTokenID: "token-a", ActionID: "heroes.death", ModeID: "use"}
				if _, err := r1Prepare(f, "alice", death, nil); err == nil {
					t.Fatal("death save available outside the dying state")
				}
			}
			f.rng.values = []int{0}
			before := state.Resources["movement"].Current.Integer()
			move := movementCommand(scene, scene.Tokens["token-a"], 1, 55, 60)
			f.server.command(ss, p, move)
			rise := &ActionExecutionRequest{CharacterID: tc.actor, ActorTokenID: "token-a", ActionID: "common.rise", ModeID: "use"}
			f.server.command(ss, p, dndActionCommand(ss, scene, "rise", 1, rise))
			attack := dndActionCommand(ss, scene, "attack", 1, workingWeaponRequest(weaponCase{actor: tc.actor, action: tc.attack, item: tc.item, target: "skeleton"}))
			f.server.command(ss, p, attack)
			for _, name := range []string{"movement", "rise", "attack"} {
				if got := ss.Receipts["alice:"+name]; got.Seq != 1 || (got.Error == "") != (tc.hp > 0) {
					t.Fatal(name, got)
				}
			}
			f.server.command(ss, dndPeer(ss, scene, "alice", "token-a"), attack)
			loaded := testServer(t, f.root)
			saved := loaded.sessions[ss.ID]
			got := saved.CharacterInstances[tc.actor]
			wantX, wantMovement, wantRolls := 50.0, before, 0
			if tc.hp > 0 {
				wantX, wantMovement, wantRolls = 55, 1524, 1
			}
			if got.ResourceCurrent["hp"].Integer() != tc.hp || got.Materialized.Stats["good"].Integer() != tc.good ||
				got.Materialized.Stats["prone"].Boolean() != (tc.hp == 0) || got.ResourceCurrent["movement"].Integer() != wantMovement ||
				saved.Scenes[scene.ID].Tokens["token-a"].X != wantX || f.rng.next != wantRolls {
				t.Fatalf("reload: HP %v, movement %v, x %v, rolls %d", got.ResourceCurrent["hp"].Interface(),
					got.ResourceCurrent["movement"].Interface(), saved.Scenes[scene.ID].Tokens["token-a"].X, f.rng.next)
			}
		})
	}
}

func TestWorkingDNDProneAttack(t *testing.T) {
	base := newDiceCommandFixture(t)
	rs := loadWorkingDND(t, base)
	for _, tc := range []struct {
		name, actor, action, item, choice, message, explanation string
		actorProne, targetProne                                 bool
		distance                                                float64
		dice                                                    []int
		hp                                                      int64
	}{
		{"actor prone", "radan", "longsword", "longsword", "", "Промах, на кости 2", "Атакующий лежит и получает помеху. Принята меньшая", true, false, 5, []int{14, 1}, 13},
		{"target prone at 5 ft", "radan", "longsword", "longsword", "", "Атака 20", "При преимуществе принята большая", false, true, 5, []int{14, 1, 2}, 7},
		{"target prone beyond 5 ft", "bandit", "crossbow", "crossbow", "beyond", "Промах, на кости 2", "При помехе принята меньшая", false, true, 6, []int{14, 1}, 13},
		{"both prone", "radan", "longsword", "longsword", "", "Атака 20", "Преимущество её погасило", true, true, 5, []int{14, 2}, 7},
		{"long range", "bandit", "crossbow_far", "crossbow", "", "Промах, на кости 2", "Дальняя дистанция даёт помеху", false, false, 100, []int{14, 1}, 13},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newDiceCommandFixture(t)
			f.server.mu.Lock()
			defer f.server.mu.Unlock()
			f.session.AppearancePacks = maps.Clone(base.session.AppearancePacks)
			reg := r1Install(t, f, rs, tc.actor, "skeleton")
			f.sceneA.MapTools.Calibration = maptools.MapCalibration{MetersPerUnit: .3048}
			token := f.sceneA.Tokens["victim"]
			token.X = f.sceneA.Tokens["token-a"].X + tc.distance
			f.sceneA.Tokens[token.ID] = token
			f.sceneA.rebuildRuntime()
			for id, prone := range map[string]bool{tc.actor: tc.actorProne, "skeleton": tc.targetProne} {
				c := f.session.CharacterInstances[id]
				preset := reg.Presets[c.PresetID]
				f.session.CharacterInstances[id] = WithStatOverride(MaterializeCharacter(c, &preset, reg), "prone", defs.BooleanStatValue(prone))
			}
			r1Resource(f, "skeleton", "hp", 13)
			f.session.CombatSettings.ActionRollMode = "automatic"
			f.rng.values = tc.dice
			req := workingWeaponRequest(weaponCase{actor: tc.actor, action: tc.action, item: tc.item, target: "skeleton"})
			p := checkCommand(t, f, "alice", req, nil)
			if tc.choice != "" {
				p = checkCommand(t, f, "alice", nil, checkReply(t, checkViewFor(f, p, "alice"), "", tc.choice))
			}
			var messages, explanations []string
			for _, entry := range f.session.ActionHistory {
				messages = append(messages, entry.Messages...)
				for _, outcome := range entry.Outcomes {
					explanations = append(explanations, outcome.Message)
				}
			}
			hp := f.session.CharacterInstances["skeleton"].ResourceCurrent["hp"].Integer()
			if p.Status != "completed" || f.rng.next != len(tc.dice) || hp != tc.hp || !strings.Contains(strings.Join(messages, " "), tc.message) {
				t.Fatalf("status %s, dice %d, HP %d, messages %v", p.Status, f.rng.next, hp, messages)
			}
			if !strings.Contains(strings.Join(explanations, " "), tc.explanation) {
				t.Fatal("missing public explanation", explanations)
			}
		})
	}
}

func TestWorkingDNDFortitudeExplanation(t *testing.T) {
	f := newDiceCommandFixture(t)
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	rs := loadWorkingDND(t, f)
	for _, tc := range []struct {
		name, reason, verdict string
		hp, after             int64
		dice                  []int
	}{
		{"nonlethal", "После урона у цели остаются хиты.", "", 15, 9, []int{15, 2}},
		{"critical", "Критическое попадание обходит стойкость.", "", 2, 0, []int{19, 2, 1}},
		{"save passed", "Удар снизил бы хиты до 0.", "Спасбросок успешен.", 2, 1, []int{15, 2, 19}},
		{"save failed", "Удар снизил бы хиты до 0.", "Спасбросок провален.", 2, 0, []int{15, 2, 0}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r1Install(t, f, rs, "radan", "zombie")
			r1Resource(f, "zombie", "hp", tc.hp)
			f.session.CombatSettings.ActionRollMode = "automatic"
			f.rng.values = tc.dice
			req := workingWeaponRequest(weaponCase{actor: "radan", action: "longsword", item: "longsword", target: "zombie"})
			p := checkCommand(t, f, "alice", req, nil)
			var explanations []string
			for _, entry := range f.session.ActionHistory {
				for _, outcome := range entry.Outcomes {
					explanations = append(explanations, outcome.Message)
				}
			}
			if text := strings.Join(explanations, " "); !strings.Contains(text, tc.reason) || !strings.Contains(text, tc.verdict) {
				t.Fatal("wrong explanation", explanations)
			}
			if p.Status != "completed" || f.rng.next != len(tc.dice) || f.session.CharacterInstances["zombie"].ResourceCurrent["hp"].Integer() != tc.after {
				t.Fatal("explanation changed the result", explanations, f.rng.next, p.Status)
			}
		})
	}
}

func TestCS2SingleShotLoad(t *testing.T) {
	for _, tc := range []struct {
		name              string
		loaded, want, die int
		outcome           string
	}{
		{"full magazine", 25, 24, 55, "hit"},
		{"last round", 1, 0, 95, "miss"},
		{"empty magazine", 0, 0, 55, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newDiceCommandFixture(t)
			f.server.mu.Lock()
			defer f.server.mu.Unlock()
			body := r1Read(t, "testdata/cs2/single-shot.toml")
			body = strings.Replace(body, "loaded=25", fmt.Sprintf("loaded=%d", tc.loaded), 1)
			reg := r1Install(t, f, r1Import(t, body), "shooter", "target")
			dndStartCombat(t, f)
			ss, scene := f.session, f.sceneA
			f.rng.values = []int{tc.die - 1}
			req := &ActionExecutionRequest{CharacterID: "shooter", ActorTokenID: "token-a", ActionID: "shot", ModeID: "use",
				SourceID: "famas", TargetTokenID: "victim", Target: &ActionInstanceRef{CharacterID: "target"}}
			f.server.command(ss, dndPeer(ss, scene, "alice", "token-a"), dndActionCommand(ss, scene, "shot", 1, req))
			c := ss.CharacterInstances["shooter"]
			item := reg.itemBindings(c.Inventory[0])
			loaded, ok := numericItemField(item, []string{"stock", "loaded"})
			reserve, reserveOK := numericItemField(item, []string{"stock", "reserve"})
			seconds, wantRolls := 6.0, 0
			if tc.outcome != "" {
				seconds, wantRolls = 3.25, 1
				if len(ss.ActionHistory) != 1 || len(ss.ActionHistory[0].Outcomes) != 1 || ss.ActionHistory[0].Outcomes[0].ID != tc.outcome {
					t.Fatal("incorrect shot result", ss.ActionHistory)
				}
			} else if len(ss.ActionHistory) != 0 {
				t.Fatal("empty magazine published a shot")
			}
			got := ss.Receipts["alice:shot"]
			if !ok || !reserveOK || loaded.Integer() != int64(tc.want) || reserve.Integer() != 4 ||
				c.ResourceCurrent["seconds"].Number() != seconds || c.ResourceCurrent["movement"].Integer() != 12000 ||
				f.rng.next != wantRolls || got.Seq != 1 || (got.Error == "") != (tc.outcome != "") ||
				len(ss.AppearancePacks) != 0 || len(ss.PendingActions) != 0 {
				t.Fatalf("shot: %+v, resources %+v, loaded %v, reserve %v, rolls %d", got, c.ResourceCurrent, loaded, reserve, f.rng.next)
			}
		})
	}
}

// The same small ruleset as the load control, with one authored burst action.
func sharedFireRules(t *testing.T) string {
	base := r1Read(t, "testdata/cs2/single-shot.toml")
	base = strings.Replace(base, `stock = {loaded=25, reserve=4}`, "shot_s = 2.75\nshot_rounds = 3\ndamage = 30\narmor_ratio = 70\ncapacity = 25\n"+`stock = {loaded=25, reserve=4}`, 1)
	base = strings.Replace(base, `actions = ["action.shot"]`, `actions = ["action.shot", "action.gun.fire"]`, 1)
	base += `
[stat.hp]
default = 100
resource = true
[stat.armor]
default = 100
resource = true
[object.vest]
name = "Бронежилет"
[[character.target.inventory]]
id = "vest"
object = "object.vest"
equipped = true

[action.gun.fire]
name = "Очередь"
target = "select(character)"
modes.use = {name="Выстрел", cost={seconds="source.shot_s"}, requirements=[{when="source.stock.loaded > 0", message="Магазин пуст"}, {when="source.stock.loaded <= source.capacity", message="Превышена ёмкость магазина"}]}
steps = [
  {id="target", kind="target", next="fire"},
  {id="fire", kind="roll", name="Попадания в корпус", locals={rounds={type="number", formula="min(source.stock.loaded, source.shot_rounds)"}},
   pool={sides=100, zero="reject", groups=[{id="shots", name="Пули", size="local.rounds"}],
         counts={all={min=1}, misses={min=71, name="Промахи"}}}, formula="count.all - count.misses", next="spend"},
  {id="spend", kind="apply", locals={
     raw={type="number", formula="result.fire * source.damage"},
     absorbed={type="number", formula="min(2 * target.stat.armor.current, floor(local.raw * (100 - source.armor_ratio) / 100))"},
     wear={type="number", formula="ceil(local.absorbed / 2)"},
     lost={type="number", formula="min(target.stat.hp.current, local.raw - local.absorbed)"}
   }, apply=[
     {path="source.stock.loaded", formula="value - local.rounds"},
     {path="target.stat.armor.current", formula="value - local.wear"},
     {path="target.stat.hp.current", formula="value - local.lost"}
   ], message="Попадания {result.fire} из {local.rounds}. Урон {local.raw}, поглощено {local.absorbed}, потеря здоровья {local.lost}, брони {local.wear}.", next="done"},
  {id="done", kind="finish"}
]

[object.test_rifle]
name = "Вторая модель"
shot_s = 1.5
shot_rounds = 2
damage = 30
armor_ratio = 70
capacity = 9
stock = {loaded=9, reserve=2}
resource_fields = {"stock.loaded"="Патроны", "stock.reserve"="Магазины"}
actions = ["action.gun.fire"]

[[character.shooter.inventory]]
id = "test_rifle"
object = "object.test_rifle"
equipped = true

[object.test_carbine]
name = "Контрольный карабин"
shot_s = 2
shot_rounds = 1
damage = 30
armor_ratio = 70
capacity = 12
stock = {loaded=12, reserve=3}
resource_fields = {"stock.loaded"="Патроны", "stock.reserve"="Магазины"}
actions = ["action.gun.fire"]

[[character.shooter.inventory]]
id = "test_carbine"
object = "object.test_carbine"
equipped = true
`
	return base
}

func TestCS2SharedFire(t *testing.T) {
	base := sharedFireRules(t)
	for _, tc := range []struct {
		id                        string
		capacity, loaded, reserve int
		dice                      []int
		hits, armor, hpLoss, wear int64
		seconds                   float64
	}{
		{"famas", 25, 25, 4, []int{55, 65, 95}, 2, 100, 42, 9, 3.25},
		{"famas", 25, 25, 4, []int{70, 71, 95}, 1, 100, 21, 5, 3.25},
		{"famas", 25, 25, 4, []int{55, 65, 70}, 3, 100, 63, 14, 3.25},
		{"famas", 25, 25, 4, []int{55, 65, 95}, 2, 3, 54, 3, 3.25},
		{"famas", 25, 2, 4, []int{55, 65}, 2, 100, 42, 9, 3.25},
		{"famas", 25, 0, 4, nil, 0, 100, 0, 0, 6},
		{"test_rifle", 9, 9, 2, []int{55, 65}, 2, 100, 42, 9, 4.5},
		{"test_carbine", 12, 12, 3, []int{55}, 1, 100, 21, 5, 4},
	} {
		for _, change := range []bool{false, true} {
			body := strings.Replace(base, fmt.Sprintf("loaded=%d", tc.capacity), fmt.Sprintf("loaded=%d", tc.loaded), 1)
			want, hp, armor := tc.hits, 100-tc.hpLoss, tc.armor-tc.wear
			if change {
				body = strings.Replace(body, "min=71", "min=46", 1)
				want, hp, armor = 0, 100, tc.armor
			}
			f := newDiceCommandFixture(t)
			f.server.mu.Lock()
			reg := r1Install(t, f, r1Import(t, body), "shooter", "target")
			dndStartCombat(t, f)
			f.session.CombatSettings.ActionRollMode = "automatic"
			placeConditionToken(f, "victim", "target", "bob", 95, 60)
			setupConditionMap(f)
			r1Resource(f, "target", "armor", tc.armor)
			r1Resource(f, "target", "hp", 100)
			f.rng.values = nil
			for _, die := range tc.dice {
				f.rng.values = append(f.rng.values, die-1)
			}
			req := r1Request(weaponCase{actor: "shooter", action: "gun.fire", target: "target"})
			req.SourceID = tc.id
			commit, err := r1Prepare(f, "alice", req, nil)
			if err == nil {
				commit.apply(f.session)
			}
			f.server.mu.Unlock()
			target := f.session.CharacterInstances["target"].ResourceCurrent
			actor := f.session.CharacterInstances["shooter"]
			if actor.ResourceCurrent["seconds"].Number() != tc.seconds || target["hp"].Integer() != hp || target["armor"].Integer() != armor {
				t.Fatalf("burst %v modified=%v: %v, %v, %v", tc, change, actor.ResourceCurrent, target, err)
			}
			item, _ := findInventoryItem(actor, tc.id)
			fields := reg.itemBindings(item)
			loaded, _ := numericItemField(fields, []string{"stock", "loaded"})
			reserve, _ := numericItemField(fields, []string{"stock", "reserve"})
			if actor.ResourceCurrent["movement"].Integer() != 12000 || loaded.Integer() != int64(tc.loaded-len(tc.dice)) || reserve.Integer() != int64(tc.reserve) {
				t.Fatal("wrong ammunition or movement", tc, actor.ResourceCurrent, loaded, reserve)
			}
			if len(tc.dice) == 0 {
				if err == nil || f.rng.next != 0 || len(f.session.ActionHistory) != 0 {
					t.Fatal("empty magazine executed", err)
				}
				continue
			}
			if err != nil {
				t.Fatal(err)
			}
			if commit.progress.Status != "completed" || len(commit.entry.NamedRolls) != 1 || commit.entry.NamedRolls[0].Check == nil ||
				len(commit.entry.NamedRolls[0].Check.Sides) != 1 || commit.entry.NamedRolls[0].Check.Sides[0].Total != want ||
				!slices.Equal(commit.entry.NamedRolls[0].Check.Sides[0].Info.Faces, tc.dice) ||
				len(f.session.ActionHistory) != 1 || len(commit.entry.Messages) != 1 ||
				f.rng.next != len(tc.dice) || commit.entry.SourceID != tc.id {
				t.Fatal(tc, change, commit.entry.Messages, actor.ResourceCurrent, loaded, reserve, f.rng.next)
			}
			if tc.id == "famas" && !change && tc.loaded == 25 && tc.hits == 2 && tc.armor == 100 {
				// Model a GM moving the spent instance between two character sheets.
				recipient := f.session.CharacterInstances["target"]
				actor.Inventory = slices.DeleteFunc(slices.Clone(actor.Inventory), func(it InventoryItem) bool { return it.ID == tc.id })
				recipient.Inventory = append(slices.Clone(recipient.Inventory), item)
				choice := ActionSource{ActionID: "gun.fire", SourceID: tc.id}
				old := mustEffectiveCharacter(t, actor, nil, reg)
				next := mustEffectiveCharacter(t, recipient, nil, reg)
				bindings, moved, err := characterActionBindings(recipient, next, reg, choice)
				if err != nil || moved == nil || slices.Contains(old.ActionSources, choice) || next.Resources["seconds"].Current.Number() != 6 {
					t.Fatal("recipient did not get independent firing rights", err)
				}
				source := bindings["source"].(map[string]any)
				for key, n := range map[string]int64{"loaded": 22, "reserve": 4} {
					v, ok := numericItemField(source, []string{"stock", key})
					if !ok || v.Integer() != n {
						t.Fatal("transfer changed ammunition", key, v)
					}
				}
			}
		}
	}
}

func TestWorkingDNDAppearance(t *testing.T) {
	f := newDiceCommandFixture(t)
	files := workingDNDEntries(t)
	gm := post(t, f.host.URL+"/api/sessions", map[string]string{"name": "D&D appearance"})
	importSpecZIP(t, f.host.URL, gm, plainZIP(t, files))
	ws := dialRaw(t, f.host.URL, gm)
	defer ws.Close()
	var scenes []SceneSummary
	if err := json.Unmarshal(read(t, ws, "campaignSnapshot")["scenes"], &scenes); err != nil || len(scenes) == 0 {
		t.Fatal("imported scene", err)
	}
	sceneID := scenes[0].ID
	subscribeDiceScene(t, ws, sceneID)
	type look struct {
		id, species, outfit string
		variants            []string
		hero                bool
	}
	looks := []look{
		{id: "radan", species: "human", outfit: "atlas.medieval.guard:mail_guard", hero: true},
		{id: "iska", species: "human", outfit: "atlas.medieval.bandit:nightshade", hero: true},
		{id: "mira", species: "human", outfit: "atlas.medieval.clergy:wandering_priest", hero: true},
		{id: "linn", species: "human", outfit: "atlas.medieval.citizen:musician", hero: true},
		{id: "wolf", species: "wolf", outfit: "none"},
		{id: "minion", species: "goblin", outfit: "atlas.medieval.bandit:alley", variants: []string{"fern", "olive"}},
		{id: "goblin", species: "goblin", outfit: "atlas.medieval.guard:wall_archer", variants: []string{"green", "ochre_dark"}},
		{id: "bandit", species: "human"},
		{id: "skeleton", species: "skeleton", outfit: "atlas.medieval.undead:fallen_soldier"},
		{id: "zombie", species: "vampire", outfit: "atlas.medieval.undead:risen_villager", variants: []string{"ash"}},
		{id: "harpy", species: "angel", outfit: "atlas.medieval.bandit:crow", variants: []string{"bronze"}},
		{id: "empyrean"},
		{id: "cyclops_oracle"},
		{id: "stone_giant"},
		{id: "shield_guardian"},
		{id: "kuo_toa"},
		{id: "clay_golem"},
		{id: "commander", species: "human", outfit: "atlas.medieval.guard:mail_guard"},
		{id: "spectator"},
		{id: "marilith"},
	}
	placed := make(map[string]string, len(looks))
	for i, want := range looks {
		cmd := Command{Type: "create", Client: "appearance", Seq: uint64(i + 1), SceneID: sceneID,
			Token: Token{X: 120 + float64(i%4)*120, Y: 120 + float64(i/4)*120, Size: 80, Opacity: 1, Color: "#ffffff"}}
		if want.hero {
			cmd.CharacterID = want.id
		} else {
			cmd.PresetID = want.id
		}
		sendCommand(t, ws, cmd)
		if issue := ackError(t, read(t, ws, "ack")); issue != "" {
			t.Fatal(want.id, issue)
		}
		f.server.mu.Lock()
		for _, token := range f.server.sessions[gm["session"]].Scenes[sceneID].Tokens {
			if token.X == cmd.Token.X && token.Y == cmd.Token.Y {
				placed[want.id] = token.CharacterInstanceID
				break
			}
		}
		f.server.mu.Unlock()
	}
	check := func(ss *Session, want look) *appearanceRecord {
		t.Helper()
		c := ss.CharacterInstances[placed[want.id]]
		r := c.Appearance
		if want.species == "" {
			if c.PresetID != want.id {
				t.Fatalf("%s: wrong instance %+v", want.id, c)
			}
			return r
		}
		if r == nil || r.Tag("species") != want.species ||
			len(want.variants) != 0 && !slices.Contains(want.variants, r.Tag("variation")) ||
			!want.hero && c.PresetID != want.id {
			t.Fatalf("%s: wrong instance or appearance %+v", want.id, r)
		}
		if err := ss.Ruleset.Registry.appearance.Validate(r); err != nil {
			t.Fatal(want.id, err)
		}
		switch want.outfit {
		case "none":
			if !r.NoOutfit || r.Outfit != "" {
				t.Fatal(want.id, "expected deliberate absence of clothing", r.Outfit)
			}
		case "":
			if r.Outfit == "" || r.NoOutfit || r.Tag("era") != "medieval" || r.Tag("profession") != "bandit" {
				t.Fatal(want.id, "outfit outside the declared constraints", r.Outfit, r.Tags)
			}
		default:
			if r.Outfit != want.outfit || r.NoOutfit {
				t.Fatal(want.id, r.Outfit)
			}
		}
		return r
	}
	f.server.mu.Lock()
	initial := make(map[string]*appearanceRecord, len(looks))
	func() {
		defer f.server.mu.Unlock()
		for _, want := range looks {
			initial[want.id] = check(f.server.sessions[gm["session"]], want)
		}
	}()
	loaded := testServer(t, f.root)
	for _, want := range looks {
		if actual := check(loaded.sessions[gm["session"]], want); !reflect.DeepEqual(actual, initial[want.id]) {
			t.Fatal(want.id, "appearance changed on reload")
		}
	}
	export := snapshotPortableExport(loaded.sessions[gm["session"]])
	exported, _, err := portableExportFiles(&export, false)
	if err != nil {
		t.Fatal(err)
	}
	for name := range files {
		if len(exported[name]) == 0 {
			t.Fatal("working file missing from portable export", name)
		}
	}
	for name := range exported {
		switch filepath.Base(name) {
		case "ATLAS-DnD-2024-v2.toml", "before-r1.toml", "after-r1.toml":
			t.Fatal("historical file in portable export", name)
		}
	}

	t.Run("browser", func(t *testing.T) {
		chrome := os.Getenv("ATLAS_CHROME")
		if chrome == "" {
			t.Skip("set ATLAS_CHROME for real browser checks")
		}
		host := httptest.NewServer(loaded.routes())
		defer host.Close()
		runRulesetBrowser(t, chrome, host.URL, gm, dndAppearanceBrowser)
	})
}

func TestWorkingDNDTOMLWithoutWardrobe(t *testing.T) {
	name := filepath.Base(workingDNDPath)
	source := r1Read(t, workingDNDPath)
	archive, err := plainArchive(t, map[string][]byte{name: []byte(source)})
	if err != nil {
		t.Fatal(err)
	}
	base := &Session{RegistryRevision: 1, CharacterRevision: 1, Ruleset: RulesetSnapshot{Registry: emptyRulesetRegistry()}}
	opts := portable.ImportOptions{Mode: "selected", SelectedFiles: []string{name}}
	if issues, incomplete := diagnosePortableImport(base, archive, opts); len(issues) != 0 || incomplete {
		t.Fatalf("TOML preview blocked: %v", issues)
	}
	result, err := buildPortableImportCandidate(context.Background(), base, archive, opts, t.TempDir(), nil, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	warnings := appendAppearanceWarnings(nil, result.Ruleset)
	if !slices.ContainsFunc(warnings, func(w portableImportIssue) bool {
		return w.File == name && strings.Contains(w.Message, "character.iska") && strings.Contains(w.Message, "atlas.medieval.bandit:nightshade")
	}) || result.Ruleset.Files[name].Source != source {
		t.Fatalf("missing wardrobe warning or lost source: %v", warnings)
	}
	if r := result.Characters["iska"].Appearance; r == nil || r.Outfit != "" || r.Tag("species") != "human" || r.Tag("gender") != "female" {
		t.Fatalf("Iska lost her authored appearance: %+v", r)
	}
	registry, err := MergeDefinitionRegistries(DefinitionRegistries{Ruleset: result.Ruleset.Registry})
	if err != nil {
		t.Fatal(err)
	}
	harpy := registry.Presets["harpy"]
	if r := registry.previewAppearance(&harpy); r == nil || r.Outfit != "" || r.Tag("variation") != "bronze" {
		t.Fatalf("harpy preview lost its appearance: %+v", r)
	}
	bandit, err := registry.GenerateCharacter("npc", "bandit", GenerationOverrides{}, "bandit")
	if r := bandit.Appearance; err != nil || r == nil || r.Outfit != "" || r.Tag("species") != "human" {
		t.Fatalf("bandit lost its appearance: %+v, %v", r, err)
	}
}

const dndAppearanceBrowser = `async () => {
  const wait = async (probe, label) => {
    for (let i=0; i<200; i++) {
      const result = probe();
      if (result) return result;
      await new Promise(resolve => setTimeout(resolve, 50));
    }
    throw Error(label);
  };
  const click = async selector => (await wait(() => document.querySelector(selector), selector)).click();
  await click('#resumeList button');
  await click('.scene-card .primary');
  await wait(() => document.querySelector('#sceneExit')?.offsetWidth, 'scene ready');
  await click('#bestiaryToggle');
  await wait(() => document.querySelector('#bestiaryMount [data-card]'), 'placed characters ready');
  const search = await wait(() => document.querySelector('#bestiaryMount [data-ui=query]'), 'bestiary search');
  for (const name of ['Радан', 'Иска', 'Мира', 'Линн', 'Волк', 'Гоблин-приспешник', 'Гоблин-воитель', 'Скелет', 'Зомби', 'Бандит', 'Гарпия', 'Командир']) {
    search.value = name;
    search.dispatchEvent(new Event('input', {bubbles:true}));
    await wait(() => [...document.querySelectorAll('#bestiaryMount [data-card]')].some(card => {
      const image = card.querySelector('img');
      return card.getAttribute('aria-label')?.startsWith(name) &&
        image && !image.hidden && image.complete && image.naturalWidth > 0;
    }), 'Portrait did not render for '+name);
  }
  for (const name of ['Эмпиреец', 'Циклоп-оракул', 'Каменный великан', 'Глиняный голем', 'Наблюдатель', 'Марилит']) {
    search.value = name;
    search.dispatchEvent(new Event('input', {bubbles:true}));
    await wait(() => [...document.querySelectorAll('#bestiaryMount [data-card]')].some(card =>
      card.getAttribute('aria-label')?.startsWith(name)), 'Preset not found for '+name);
  }
  return true;
}`
