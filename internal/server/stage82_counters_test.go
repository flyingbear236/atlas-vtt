package server

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	defs "planar/internal/definition"
	"planar/internal/maptools"
)

func TestStage82Regrowth(t *testing.T) {
	for _, tc := range []struct {
		preset            string
		acid              bool
		fireDefense       string
		hits, threshold   int64
		hitPoints, onTurn int64
	}{
		{preset: "troll", hits: 1, threshold: 1, hitPoints: 64, onTurn: 64},
		{preset: "troll", acid: true, hits: 1, threshold: 1, hitPoints: 64, onTurn: 64},
		{preset: "troll", fireDefense: "damage_immunity", hits: 1, threshold: 1, hitPoints: 70, onTurn: 85},
		{preset: "test_hydra", hits: 2, threshold: 10, hitPoints: 58, onTurn: 58},
		{preset: "test_hydra", acid: true, hits: 2, threshold: 10, hitPoints: 58, onTurn: 68},
		{preset: "test_hydra", fireDefense: "damage_resistance", hits: 2, threshold: 10, hitPoints: 64, onTurn: 74},
	} {
		t.Run(fmt.Sprintf("%s/%t/%s", tc.preset, tc.acid, tc.fireDefense), func(t *testing.T) {
			f := newDiceCommandFixture(t)
			s, ss, sc := f.server, f.session, f.sceneA
			s.mu.Lock()
			defer s.mu.Unlock()
			reg := r1Install(t, f, loadWorkingDND(t, f, func(src string) string {
				example := r1Read(t, "testdata/dnd2024/counters.toml")
				if tc.acid {
					example = strings.Replace(example, "kind=\"'огненный'\"", "kind=\"'кислотный'\"", 1)
				}
				return src + "\n" + example
			}), "test_pyromancer", tc.preset)
			preset := reg.Presets[tc.preset]
			ss.CharacterInstances["second"] = NewCharacterInstance("second", &preset)
			if tc.fireDefense != "" {
				c := MaterializeCharacter(ss.CharacterInstances[tc.preset], &preset, reg)
				ss.CharacterInstances[tc.preset] = WithStatOverride(c, tc.fireDefense, defs.StringStatValue("огненный"))
			}
			placeConditionToken(f, "token-a", "test_pyromancer", "alice", 50, 60)
			placeConditionToken(f, "victim", tc.preset, "bob", 54, 60)
			placeConditionToken(f, "second", "second", "bob", 58, 60)
			setupConditionMap(f)
			for seq := uint64(1); seq <= 2; seq++ {
				stage81Grant(t, f, sc, "victim", "enable_regrowth", "regrowth", seq)
			}
			stage81Grant(t, f, sc, "second", "enable_regrowth", "regrowth", 3)
			if len(ss.CharacterInstances[tc.preset].TimedEffects) != 1 {
				t.Fatal("regrowth was registered twice")
			}
			r1Resource(f, tc.preset, "hp", 70)
			r1Resource(f, "second", "hp", 70)
			dndStartCombat(t, f)
			target := &ActionInstanceRef{CharacterID: tc.preset}
			req := &ActionExecutionRequest{ActorTokenID: "token-a", CharacterID: "test_pyromancer", ActionID: "test_ember", ModeID: "use", Target: target, TargetTokenID: "victim"}
			bob := dndPeer(ss, sc, "bob", "victim")
			cmd := dndActionCommand(ss, sc, "ember", 1, req)
			s.command(ss, bob, cmd)
			if ss.Receipts["bob:ember"].Error == "" || ss.CharacterInstances["test_pyromancer"].ResourceCurrent["act"].Integer() != 1 {
				t.Fatal("foreign player changed a resource or paid for an action")
			}
			alice := dndPeer(ss, sc, "alice", "token-a")
			for hit := int64(1); hit <= tc.hits; hit++ {
				cmd.Seq = uint64(hit)
				r1Resource(f, "test_pyromancer", "act", 1)
				s.command(ss, alice, cmd)
				if ss.Receipts["alice:ember"].Error != "" || ss.CharacterInstances["test_pyromancer"].ResourceCurrent["act"].Integer() != 0 {
					t.Fatal("fire did not commit once", ss.Receipts["alice:ember"].Error)
				}
				count := len(ss.ActionHistory)
				s.command(ss, alice, cmd)
				if len(ss.ActionHistory) != count {
					t.Fatal("replayed fire created another hit")
				}
			}
			assert := func(live *Session, wantHP, wantRemaining int64) {
				t.Helper()
				c := live.CharacterInstances[tc.preset]
				state := mustEffectiveCharacter(t, c, &preset, reg)
				if state.Resources["hp"].Current.Integer() != wantHP || state.Resources["regrowth_window"].Current.Integer() != wantRemaining ||
					live.CharacterInstances["second"].ResourceCurrent["hp"].Integer() != 70 || live.CharacterInstances["second"].ResourceCurrent["regrowth_window"].Type() != "" {
					t.Fatal("unexpected recipient, hit points or fire counter", state.Resources, live.CharacterInstances["second"].ResourceCurrent)
				}
			}
			remaining := tc.threshold
			if !tc.acid || tc.preset == "troll" {
				remaining = max(0, tc.threshold-(70-tc.hitPoints))
			}
			assert(ss, tc.hitPoints, remaining)
			loaded := testServer(t, f.root)
			live := loaded.sessions[ss.ID]
			scene := live.Scenes[sc.ID]
			loaded.mu.Lock()
			defer loaded.mu.Unlock()
			count := len(live.ActionHistory)
			loaded.command(live, dndPeer(live, scene, "alice", "token-a"), cmd)
			assert(live, tc.hitPoints, remaining)
			if len(live.ActionHistory) != count {
				t.Fatal("replayed fire after loading")
			}
			liveFixture := f
			liveFixture.server, liveFixture.session = loaded, live
			if err := stage81Initiative(t, liveFixture, "gm", scene, "initiative", 2, "next", "", time.Now()); err != "" {
				t.Fatal(err)
			}
			assert(live, tc.onTurn, tc.threshold)
			for seq := uint64(3); seq <= 4; seq++ {
				if err := stage81Initiative(t, liveFixture, "gm", scene, "initiative", seq, "next", "", time.Now()); err != "" {
					t.Fatal(err)
				}
			}
			healing := int64(10)
			if tc.preset == "troll" {
				healing = 15
			}
			assert(live, min(preset.Stats["hits"].Integer(), tc.onTurn+healing), tc.threshold)
		})
	}
}

func TestStage82HydraBites(t *testing.T) {
	for _, heads := range []int{1, 2} {
		t.Run(fmt.Sprint(heads), func(t *testing.T) {
			f := newDiceCommandFixture(t)
			f.server.mu.Lock()
			defer f.server.mu.Unlock()
			r1Install(t, f, loadWorkingDND(t, f, func(src string) string {
				return src + "\n" + r1Read(t, "testdata/dnd2024/counters.toml")
			}), "test_hydra", "test_pyromancer")
			placeConditionToken(f, "token-a", "test_hydra", "alice", 50, 60)
			placeConditionToken(f, "victim", "test_pyromancer", "bob", 54, 60)
			setupConditionMap(f)
			dndStartCombat(t, f)
			f.rng.values = []int{17, 1, 0, 17, 1}
			req := r1Request(weaponCase{actor: "test_hydra", target: "test_pyromancer", action: "test_hydra_bites"})
			req.SourceID = ""
			r1Resource(f, "test_hydra", "test_heads", 3)
			if _, err := r1Prepare(f, "alice", req, nil); err == nil || f.rng.next != 0 ||
				f.session.CharacterInstances["test_hydra"].ResourceCurrent["act"].Integer() != 1 {
				t.Fatal("invalid number of heads executed or spent the action")
			}
			r1Resource(f, "test_hydra", "test_heads", int64(heads))
			p := checkCommand(t, f, "alice", req, nil)
			charge := f.session.CharacterInstances["test_hydra"].ResourceCurrent["act"].Integer()
			dice := f.rng.next
			wantDice := heads + 1
			if p.Status != "completed" || charge != 0 || p.Compound == nil || len(p.Compound.History) != heads || dice != wantDice {
				t.Fatal("wrong number of bites, dice or action payments", heads, p.Status, charge, p.Compound, dice)
			}
		})
	}
}

func TestStage82V5Interval(t *testing.T) {
	f := newDiceCommandFixture(t)
	s, ss, sc := f.server, f.session, f.sceneA
	s.mu.Lock()
	defer s.mu.Unlock()
	reg := r1Install(t, f, r1Parse(t, "testdata/v5/social.toml"), "interval", "hero")
	ss.rebuildBoundaryRefills()
	dndStartCombat(t, f)
	req := &ActionExecutionRequest{ActorTokenID: "token-a", CharacterID: "interval", ActionID: "persuade"}
	alice := dndPeer(ss, sc, "alice", "token-a")
	check := func(successes, events int64) {
		t.Helper()
		state := mustEffectiveCharacter(t, ss.CharacterInstances["interval"], nil, reg)
		if state.Resources["interval_successes"].Current.Integer() != successes || state.Resources["interval_tests"].Current.Integer() != events ||
			ss.CharacterInstances["hero"].ResourceCurrent["interval_tests"].Type() != "" {
			t.Fatalf("interval successes=%d, events=%d, want %d/%d",
				state.Resources["interval_successes"].Current.Integer(), state.Resources["interval_tests"].Current.Integer(), successes, events)
		}
	}
	f.rng.values = []int{9, 9, 6, 2, 0, 0, 2, 4, 3, 1}
	for i := uint64(1); i <= 2; i++ {
		stream := fmt.Sprintf("v5-interval-%d", i)
		cmd := dndActionCommand(ss, sc, stream, 1, req)
		s.command(ss, alice, cmd)
		if receipt := ss.Receipts["alice:"+stream]; receipt.Error != "" || receipt.Action == nil {
			t.Fatal("roll did not complete", receipt.Error)
		}
		for _, progress := range ss.PendingActions {
			view := checkViewFor(f, progress, "alice")
			if i == 1 {
				check(8, 3)
			} else {
				check(3, 2)
			}
			answer := dndActionCommand(ss, sc, stream, 2, nil)
			answer.ActionStep = checkReply(t, view, "actor", "keep")
			s.command(ss, alice, answer)
			if err := ss.Receipts["alice:"+stream].Error; err != "" {
				t.Fatal(err)
			}
			cmd = answer
		}
		s.command(ss, alice, cmd)
		check(3, 3-int64(i))
		if f.rng.next != int(i)*5 {
			t.Fatal("repeat changed the number of dice", f.rng.next)
		}
	}
	for seq := uint64(2); seq <= 3; seq++ {
		step := &maptools.InitiativeCommand{Operation: "next", TokenID: sc.Initiative.Active, TurnID: sc.Initiative.TurnID, Round: sc.Initiative.Round}
		s.command(ss, dndPeer(ss, sc, "gm", "token-a"), Command{Type: "initiativeUpdate", SceneID: sc.ID, Client: "initiative", Seq: seq, BattleContext: ss.combatContext(), InitiativeCommand: step})
		if err := ss.Receipts["gm:initiative"].Error; err != "" {
			t.Fatal(err)
		}
		if seq == 2 {
			check(3, 1)
		} else {
			check(8, 3)
			current := ss.CharacterInstances["interval"].ResourceCurrent
			if _, held := current["interval_tests"]; held {
				t.Fatal("round reset retained the spent event counter")
			}
		}
	}
}

func TestStage82ConditionalApplyValidation(t *testing.T) {
	base := `
[stat.stock]
default = 1
resource = true
[action.test]
name = "Условная запись"
apply = {path="actor.stat.stock.current", formula="value - 1", when="stat.stock.current > 0"}
`
	for _, condition := range []string{"1", "1d6 > 1"} {
		if _, err := ParseRulesetTOML([]byte(strings.Replace(base, "stat.stock.current > 0", condition, 1))); err == nil {
			t.Fatal("accepted invalid predicate", condition)
		}
	}
	r1Import(t, base)
}

func TestStage82RegrowthBrowser(t *testing.T) {
	chrome := os.Getenv("ATLAS_CHROME")
	if chrome == "" {
		t.Skip("set ATLAS_CHROME for real browser checks")
	}
	f := newDiceCommandFixture(t)
	s, ss, sc := f.server, f.session, f.sceneA
	s.mu.Lock()
	r1Install(t, f, loadWorkingDND(t, f, func(src string) string {
		return src + "\n" + r1Read(t, "testdata/dnd2024/counters.toml")
	}), "test_pyromancer", "troll")
	for _, token := range []Token{
		placeConditionToken(f, "token-a", "test_pyromancer", "alice", 350, 200),
		placeConditionToken(f, "victim", "troll", "bob", 420, 200),
	} {
		token.Size = 42
		sc.Tokens[token.ID] = token
	}
	setupConditionMap(f)
	r1Resource(f, "troll", "hp", 70)
	s.mu.Unlock()
	run, capture := impactBrowserTools(t)
	gm, _, closeGM := openRulesetBrowser(t, chrome, f.host.URL, f.gm)
	defer closeGM()
	run(gm, impactBrowserSetup+`
 await select('Тролль');
 const start=await wait(()=>{
  const control=q('[data-action-id="enable_regrowth"] .character-source-roll-content');
  if(control)return control;
  const tab=[...document.querySelectorAll('.character-action-section-tabs [role="tab"]')].find(t=>t.textContent.includes('Тактика'));
  if(tab?.getAttribute('aria-selected')==='false')tab.click();
 }, 'Включить регенерацию');
 start.click();
 await click('#characterClose');
 await click('#diceJournalToggle');
 await wait(()=>q('#diceJournal')?.textContent.includes('регенерация включена'),'подтверждение');
 `)
	s.mu.Lock()
	if len(ss.CharacterInstances["troll"].TimedEffects) != 1 {
		s.mu.Unlock()
		t.Fatal("regeneration button did not attach the effect")
	}
	dndStartCombat(t, f)
	s.mu.Unlock()
	alice, _, closeAlice := openRulesetBrowser(t, chrome, f.host.URL, f.alice)
	defer closeAlice()
	run(alice, impactBrowserSetup+`
 await select('Источник огня');
 await action('test_ember','Проверка 8.2');
 await pick(420,200);
 await wait(()=>q('.character-action-target-prompt').hidden,'выбран тролль');
 await click('#characterClose');await click('#diceJournalToggle');
 await wait(()=>q('#diceJournal')?.textContent.includes('огненный урон после защиты 6'),'подтверждённый урон');
 if(primary()||document.body.innerText.includes('Порог регенерации'))throw Error('лишний запрос или чужой счётчик');
 `)
	gm.call("Emulation.setDeviceMetricsOverride", map[string]any{"width": 760, "height": 780, "deviceScaleFactor": 1, "mobile": false})
	run(gm, `
 const {q,click,wait}=impactUI;
 await click('.combat-hud-end:not(:disabled)');
 const row=await wait(()=>[...document.querySelectorAll('.combat-hud-resource')].find(r=>r.textContent.includes('Порог регенерации')), 'порог тролля');
 if(!row.querySelector('.combat-hud-value').textContent.replaceAll(' ','').includes('1/1'))throw Error(row.textContent);
 const prompt=[...document.querySelectorAll('.rollbox .choices .primary:not(:disabled)')].find(el=>el.checkVisibility());
 if(q('#characterPanel').checkVisibility()||prompt)throw Error('Видимая карточка: '+prompt?.textContent);
 const visible=()=>{
   const bounds=q('.combat-hud-resources').getBoundingClientRect(), rect=row.getBoundingClientRect();
   return rect.left>=bounds.left-1&&rect.right<=bounds.right+1;
 };
 if(!visible())q('.combat-hud-nav button[title="Следующая страница"]:not(:disabled)')?.click();
 await wait(visible,'порог полностью виден');
 `)
	capture(gm, "stage82-regrowth")
	s.mu.Lock()
	defer s.mu.Unlock()
	if sc.Initiative.Active != "victim" || ss.CharacterInstances["troll"].ResourceCurrent["hp"].Integer() != 64 {
		t.Fatal("fire did not delay healing for the own-turn boundary")
	}
}
