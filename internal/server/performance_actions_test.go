package server

import (
	"context"
	"fmt"
	"reflect"
	"runtime"
	"runtime/metrics"
	"runtime/pprof"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/pelletier/go-toml/v2"

	"planar/internal/maptools"
)

// Production now uses the pure call. The S2 control has only physical
// weapons, skeletons and zombies. Keep the original inline vulnerability
// calculation for that workload, with the same public explanation.
func inlineWeaponImpact(t testing.TB) func(string) string {
	return func(src string) string {
		return editDND(t, src, "action", "weapon", func(body map[string]any) {
			var variant map[string]any
			if err := toml.Unmarshal([]byte(`
writes=[
  {path="target.stat.hp.current", formula="value + local.delta"},
  {path="target.stat.prone.base", formula="value OR (target.stat.level > 0 AND local.amount >= target.stat.hp.current)"},
  {path="target.stat.good.base", formula="if(local.amount > 0 AND value >= 3, 0, value)"},
  {path="target.stat.bad.base", formula="if(target.stat.level == 0 OR local.amount <= 0, value, if(local.amount >= target.stat.hp.current + target.stat.hp, 3, if(target.stat.hp.current == 0, min(3, value + if(result.outcome == 'critical', 2, 1)), value)))"},
]
[[steps]]
id = "resolve"
locals = {
  weak={type="boolean", formula="source.damage_kind == 'дробящий' AND target.stat.blunt_weak"},
  amount={type="number", formula="max(0, result.damage) * if(local.weak, 2, 1)"},
  protection={type="text", formula="if(local.weak, ' Уязвимость.', '')"}
}
kind = "branch"
cases = [{id="last", name="Стойкость нежити", when="target.stat.fortitude AND target.stat.hp.current > 0 AND local.amount >= target.stat.hp.current AND result.outcome != 'critical'", next="save"}]
otherwise = {id="regular", name="Урон", next="remind"}

[[steps]]
id = "save"
kind = "roll"
next = "resist"
name = "Стойкость нежити · Телосложение"
formula = "1d20 + target.stat.trained_con.bonus"
roll_info = {kind="save", face=true}
check = {role="target", threshold="5 + local.amount", success="saved", reroll={role="target", when="loss", mode="replace", resource="heroic", amount=1}, bonus={stat="inspired", sides=6}}

[[steps]]
id = "resist"
kind = "branch"
cases = [{id="pass", name="Стойкость помогла", when="result.saved", next="stand"}]
otherwise = {id="fail", name="Стойкость не помогла", next="remind"}

[[steps]]
id = "stand"
locals = {lost={type="number", formula="target.stat.hp.current - 1"}}
kind = "apply"
next = "done"
grant = {effect="effect.sap_penalty", expires={at="turn_start", of="source"}, source="actor", when="param.melee AND source.mastery == 'sap' AND stat.sap"}
message = "{actor.name} · {param.label}{local.distance} по цели {target.name}. Атака {result.die}, {source.damage_kind} урон {local.amount}.{local.protection} {target.name} остаётся с 1 хитом. Спасбросок {result.save}. Потеря хитов {local.lost}."
apply = [
  {path="target.stat.hp.current", formula="1"},
  {path="actor.stat.sneak_charge.current", when="local.spend_sneak", formula="0"},
  {path="actor.stat.edge.base", formula="0"},
  {path="actor.stat.hindered.base", formula="false"},
  {path="target.stat.guiding.base", formula="false"}
]

`), &variant); err != nil {
				t.Fatal(err)
			}
			if dndRun(t, body, "impact")["action"] != "action.impact" || dndStep(t, body, "damage")["next"] != "impact" {
				t.Fatal("expected impact after weapon damage")
			}
			body["target_stats"] = append(body["target_stats"].([]any), "stat.bad", "stat.good", "stat.prone")
			dndStep(t, body, "damage")["next"] = "resolve"
			remind := dndStep(t, body, "remind")
			remind["locals"] = map[string]any{"delta": map[string]any{"type": "number", "formula": "0 - min(max(0, target.stat.hp.current), local.amount)"}}
			mastery := dndRow(t, remind, "cases", "mastery")
			mastery["when"] = strings.ReplaceAll(mastery["when"].(string), "result.impact.damage", "local.amount")
			inline := strings.NewReplacer("result.impact.damage", "local.amount", "result.impact.heal", "0", "result.impact.note", "local.protection")
			for _, id := range []string{"apply", "sap"} {
				step := dndStep(t, body, id)
				step["message"] = inline.Replace(step["message"].(string)) + " Изменение хитов {local.delta}."
				step["apply"] = slices.Concat(variant["writes"].([]any), step["apply"].([]any))
			}
			steps := body["steps"].([]any)
			at := slices.IndexFunc(steps, func(step any) bool { return step.(map[string]any)["id"] == "impact" })
			body["steps"] = slices.Replace(steps, at, at+1, variant["steps"].([]any)...)
		})
	}
}

func TestWeaponDamageCall(t *testing.T) {
	f := newDiceCommandFixture(t)
	normal, extra := loadWorkingDND(t, f, inlineWeaponImpact(t)), loadWorkingDND(t, f)
	if len(weaponCases) != 16 || strings.Contains(normal.Registry.Actions["weapon"].V04.TOML(), "action.impact") || !strings.Contains(extra.Registry.Actions["weapon"].V04.TOML(), "action.impact") {
		t.Fatal("missing weapon workload")
	}
	for _, manual := range []bool{false, true} {
		for _, c := range weaponCases {
			c = workingWeaponCase(c)
			a, b := observeWeapon(t, f, normal, c, manual), observeWeapon(t, f, extra, c, manual)
			// The recipient adds named outcomes and has its own HUD step.
			// Compare every write, die, pause and final message.
			a.Events, b.Events, a.Views, b.Views, a.Outcomes, b.Outcomes = nil, nil, nil, nil, nil, nil
			if !reflect.DeepEqual(a, b) || a.Dice != len(c.dice) {
				t.Fatalf("changed damage call %s/%s manual=%v: %+v vs %+v", c.actor, c.item, manual, a, b)
			}
		}
	}
}

// One op is one pass over all 16 attacks, including actual continuations.
// Install fresh fixtures and enable sneak only before the timed loop.
// Commits replace character values, so reset the two affected slots by value.
func BenchmarkWeaponComposition(b *testing.B) {
	for _, mode := range []string{"automatic", "manual"} {
		for _, variant := range []string{"base", "call"} {
			b.Run(mode+"/"+variant, func(b *testing.B) {
				var edits []func(string) string
				if variant == "base" {
					edits = append(edits, inlineWeaponImpact(b))
				}
				var rs RulesetSnapshot
				var attacks []func()
				for i, c := range weaponCases {
					f := newDiceCommandFixture(b)
					if i == 0 {
						rs = loadWorkingDND(b, f, edits...)
						if strings.Contains(rs.Registry.Actions["weapon"].V04.TOML(), "action.impact") != (variant == "call") {
							b.Fatal("wrong weapon composition")
						}
					}
					c = workingWeaponCase(c)
					r1Install(b, f, rs, c.actor, c.target)
					if c.actor == "iska" && c.choice != "" {
						dndIskaAction(b, f, "common.sneak_choice")
					}
					if c.target == "zombie" {
						r1Resource(f, c.target, "hp", 2)
					}
					ss := f.session
					ss.CombatSettings.ActionRollMode = mode
					actor, target := ss.CharacterInstances[c.actor], ss.CharacterInstances[c.target]
					throws := rs.actionPlans[c.action].dropsItem
					attacks = append(attacks, func() {
						// Restore both sides of the throw before replaying this fixture.
						if throws {
							for id, e := range f.sceneA.Elements {
								if groundItem(e) != nil {
									delete(f.sceneA.Elements, id)
									f.sceneA.applyElementRuntimeChange(e, true, SceneElement{}, false)
								}
							}
						}
						actorEffects := len(ss.CharacterInstances[c.actor].TimedEffects)
						targetEffects := len(ss.CharacterInstances[c.target].TimedEffects)
						ss.CharacterInstances[c.actor], ss.CharacterInstances[c.target] = actor, target
						if actorEffects != len(actor.TimedEffects) {
							ss.trackTimedCharacter(c.actor, time.Now())
						}
						if targetEffects != len(target.TimedEffects) {
							ss.trackTimedCharacter(c.target, time.Now())
						}
						ss.ActionHistory = nil
						f.rng.next, f.rng.values = 0, c.dice
						if o := playWeapon(b, f, c); o.Dice != len(c.dice) {
							b.Fatal("unexpected dice count", c)
						}
					})
				}
				b.ReportAllocs()
				runtime.GC()
				start := diagnosticCPU()
				pprof.SetGoroutineLabels(pprof.WithLabels(context.Background(), pprof.Labels("weapon", mode+"-"+variant)))
				defer pprof.SetGoroutineLabels(context.Background())
				for b.Loop() {
					for _, attack := range attacks {
						attack()
					}
				}
				runtime.GC()
				end := diagnosticCPU()
				b.ReportMetric((end-start)*1000/float64(b.N), "go-cpu-ms/op")
			})
		}
	}
}

func BenchmarkTargetAdmission(b *testing.B) {
	for _, n := range []int{10, 50, 100} {
		for _, condition := range []bool{false, true} {
			b.Run(fmt.Sprintf("when=%t/n=%d", condition, n), func(b *testing.B) {
				f := newDiceCommandFixture(b)
				rs := loadWorkingDND(b, f, func(src string) string {
					if !condition {
						return editDND(b, src, "action", "heroes.aid", func(body map[string]any) {
							if body["target_when"] != "target.stat.hp.dying" {
								b.Fatal("unexpected aid condition")
							}
							delete(body, "target_when")
						})
					}
					return src
				})
				if (rs.actionPlans["heroes.aid"].targetWhen != nil) != condition {
					b.Fatal("wrong condition")
				}
				r1Install(b, f, rs, "mira", "iska")
				sc, ss := f.sceneA, f.session
				sc.MapTools.Calibration = maptools.MapCalibration{MetersPerUnit: .3048, CellSize: 5}
				token := sc.Tokens["victim"]
				token.X, token.Y, token.OwnerIDs = sc.Tokens["token-a"].X+1, sc.Tokens["token-a"].Y, []string{"bob"}
				delete(sc.Tokens, "victim")
				for i := range n - 1 {
					id := fmt.Sprintf("target-%03d", i)
					ch := cloneCharacterInstance(ss.CharacterInstances["iska"])
					ch.ID, ch.Name = id, id
					ss.CharacterInstances[id] = ch
					if i%2 == 0 {
						r1Resource(f, id, "hp", 0)
					}
					token.ID, token.CharacterInstanceID = id, id
					sc.Tokens[id] = token
				}
				sc.rebuildRuntime()
				rebuildCharacterReferences(ss)
				peer := dndPeer(ss, sc, "alice", "token-a")
				cmd := Command{SceneID: sc.ID, Action: &ActionExecutionRequest{ActionID: "heroes.aid", CharacterID: "mira", ActorTokenID: "token-a", ModeID: "use"}}
				want := n // The healthy actor is also visible.
				if condition {
					want = n / 2
				}
				b.ReportAllocs()
				runtime.GC()
				start := diagnosticCPU()
				for b.Loop() {
					f.server.sendActionTargets(ss, peer, cmd)
					msg := (<-peer.out).(map[string]any)
					if options, ok := msg["targets"].([]actionTargetOption); !ok || len(options) != want {
						b.Fatal("wrong candidates", len(options), want, msg["error"])
					}
				}
				runtime.GC()
				end := diagnosticCPU()
				b.ReportMetric((end-start)*1000/float64(b.N), "go-cpu-ms/op")
			})
		}
	}
}

// Go CPU class counters are updated at GC boundaries. Use the same estimate
// on every OS, including VMs whose process timers return zero for short runs.
func diagnosticCPU() float64 {
	samples := []metrics.Sample{{Name: "/cpu/classes/total:cpu-seconds"}, {Name: "/cpu/classes/idle:cpu-seconds"}}
	metrics.Read(samples)
	return samples[0].Value.Float64() - samples[1].Value.Float64()
}
