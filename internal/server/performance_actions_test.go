package server

import (
	"context"
	"fmt"
	"reflect"
	"runtime"
	"runtime/metrics"
	"runtime/pprof"
	"strings"
	"testing"
	"time"

	"planar/internal/maptools"
)

// Exercise exactly one more pure call on a hit. Keep the public entries,
// damage dice, branches and writes identical to those in the working file.
func extraDamageCall(src string) string {
	const start = "id = \"resolve\"\nlocals = {raw={type=\"number\", formula=\"max(0, result.damage) * if(param.melee AND source.damage_kind == 'дробящий' AND target.stat.blunt_weak, 2, 1)\"}}"
	src = strings.Replace(src, "next = \"resolve\"\n\n[[action.weapon.steps]]", "next = \"physical\"\n\n[[action.weapon.steps]]", 1)
	return strings.Replace(src, start, `id = "physical"
kind = "call"
locals = {blunt={type="boolean", formula="param.melee AND source.damage_kind == 'дробящий'"}, weak={type="boolean", formula="target.stat.blunt_weak"}}
name = "Физический урон"
source = "none"
target = "none"
commit = "one"
candidates = [{id="compute", action="action.physical_damage", args={damage="result.damage", blunt="local.blunt", weak="local.weak"}}]
next = "resolve"

[[action.weapon.steps]]
id = "resolve"
locals = {raw={type="number", formula="result.physical.amount"}}`, 1) + `
[action.physical_damage]
call_only = true
params = {damage="number", blunt="boolean", weak="boolean"}
returns = {amount="number"}
steps = [{id="done", kind="finish", output={amount="max(0, param.damage) * if(param.blunt AND param.weak, 2, 1)"}}]
`
}

func TestWeaponDamageCall(t *testing.T) {
	f := newDiceCommandFixture(t)
	normal, extra := loadWorkingDND(t, f), loadWorkingDND(t, f, extraDamageCall)
	if len(weaponCases) != 16 || !strings.Contains(extra.Registry.Actions["weapon"].V04.TOML(), "physical_damage") {
		t.Fatal("missing weapon workload")
	}
	for _, manual := range []bool{false, true} {
		for _, c := range weaponCases {
			c = workingWeaponCase(c)
			a, b := observeWeapon(t, f, normal, c, manual), observeWeapon(t, f, extra, c, manual)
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
				if variant == "call" {
					edits = append(edits, extraDamageCall)
				}
				var rs RulesetSnapshot
				var attacks []func()
				for i, c := range weaponCases {
					f := newDiceCommandFixture(b)
					if i == 0 {
						rs = loadWorkingDND(b, f, edits...)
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
					attacks = append(attacks, func() {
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
						return strings.Replace(src, `target_when = "target.stat.hp.dying"`, "", 1)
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
