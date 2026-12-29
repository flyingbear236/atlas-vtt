package server

import (
	"fmt"
	"testing"
	"time"
)

// Reuse the two player anchors and 500 NPC routes. Count the pairs that
// actually reach auraCrossings, including any overlapping emitters.
func BenchmarkAreaPassage(b *testing.B) {
	for _, mode := range []string{"plain", "stationary", "local", "several", "overlap"} {
		b.Run(mode, func(b *testing.B) { measurePassage(b, mode, false) })
	}
}

// The old revision has only the geometry kernel for a moving free center.
// Measure resolution and rollback of its actual contacts separately.
func BenchmarkAreaMovement(b *testing.B) {
	for _, mode := range []string{"local", "several", "overlap"} {
		b.Run(mode, func(b *testing.B) { measurePassage(b, mode, true) })
	}
}

func measurePassage(b *testing.B, mode string, resolve bool) {
	f, _, cmd := movingPicker(b, "G")
	ss, sc := f.session, f.sceneA
	at := cmd.at
	from := sc.Tokens["npc-000"]
	if mode == "plain" {
		sc.Areas = nil
	}
	var point AreaEffect
	if mode == "local" || mode == "several" || mode == "overlap" {
		point = sc.Areas[0]
		rule := *point.Aura
		point.Aura = &rule
		rule.TokenID, rule.PointPlayer = "", true
		point.ID = "point"
		point.Center.X, point.Center.Y, point.RadiusMeters = 125, 100, 1
		from, _ = point.auraSource(sc)
		if mode == "overlap" {
			startPickerRoutes(b, f, at, false)
			at = at.Add(2500 * time.Millisecond)
			if err := f.server.settleNPCEvents(at); err != nil {
				b.Fatal(err)
			}
		} else {
			n := 3
			if mode == "several" {
				n = 12
			}
			for i := range n {
				t := sc.Tokens[fmt.Sprintf("npc-%03d", i)]
				t.X, t.Y = 136+float64(i*2), 100
				sc.Tokens[t.ID] = t
			}
			sc.rebuildRuntime()
		}
	}
	to := from
	to.X += 40
	path := auraPath{from, to}
	sc.NPCBehavior = &npcBehavior{}
	if resolve {
		point.Aura.Controller = "npc-500"
		point.Source = ActionInstanceRef{CharacterID: point.Aura.CharacterID}
		sc.Areas = append(sc.Areas, point)
		measureCenterMove(b, ss, sc, at, point, path, "")
		return
	}
	b.ReportAllocs()
	var contacts int
	sc.npcWork.AuraPairs = 0
	for b.Loop() {
		if point.ID != "" {
			contacts += len(ss.appendAuraEventsAt(nil, sc, point, &path, "move", at, false))
			if mode == "overlap" {
				npc := sc.tokenAt("npc-001", at)
				end := npc
				end.X -= 25
				contacts += len(ss.auraEventsAt(sc, &auraPath{npc, end}, "move", at))
			}
		} else {
			contacts += len(ss.auraEventsAt(sc, &path, "move", at))
		}
	}
	b.ReportMetric(float64(sc.npcWork.AuraPairs)/float64(b.N), "pairs/op")
	b.ReportMetric(float64(contacts)/float64(b.N), "contacts/op")
}

func BenchmarkAreaCarry(b *testing.B) {
	f, _, cmd := movingPicker(b, "G")
	ss, sc := f.session, f.sceneA
	rs, err := ParseRulesetTOML([]byte(npc500Rules + npc500Extra + fmt.Sprintf(movingPickerRules, "< 100000", "1") + `
[effect.ride]
application=["action"]
kind="periodic"
apply={path="target.stat.hp.current",formula="value - 1"}
movement_link={follow=true}
`))
	if err != nil {
		b.Fatal(err)
	}
	ss.Ruleset = rs
	a := sc.Areas[0]
	a.Aura.Controller, a.Aura.TokenID, a.Aura.PointPlayer = "npc-500", "", true
	a.Source = ActionInstanceRef{CharacterID: a.Aura.CharacterID}
	a.Center.X, a.Center.Y, a.RadiusMeters = 125, 100, 1
	passenger := sc.Tokens["npc-000"]
	passenger.X, passenger.Y = 125, 106
	sc.Tokens[passenger.ID] = passenger
	a.Aura.Contacts = map[string]auraContact{passenger.CharacterInstanceID: {Inside: true}}
	sc.Areas = []AreaEffect{a}
	sc.rebuildRuntime()
	sc.NPCBehavior = &npcBehavior{}
	c := ss.CharacterInstances[passenger.CharacterInstanceID]
	c.TimedEffects = []TimedEffect{{ID: "ride", EffectID: "ride", Source: a.Source, Recipient: c.ID, RemainingMS: -1, MovementLink: &movementLinkAddress{Scene: sc.ID, Source: a.Aura.Controller, AreaID: a.ID, Recipient: passenger.ID}}}
	ss.CharacterInstances[c.ID] = c
	ss.indexEffectLinks(c.ID)
	from, _ := a.auraSource(sc)
	to := from
	to.X += 40
	measureCenterMove(b, ss, sc, cmd.at, a, auraPath{from, to}, passenger.ID)
}

func measureCenterMove(b *testing.B, ss *Session, sc *Scene, at time.Time, a AreaEffect, path auraPath, passenger string) {
	b.ReportAllocs()
	sc.npcWork.AuraPairs, sc.npcWork.AuraContacts = 0, 0
	for b.Loop() {
		batch := effectClockBatch{ss: ss, clockTime: at, maneuver: &combatManeuver{Path: path, RawCost: "0", Cause: &actionMovementCause{AreaID: a.ID, Kind: "walk"}}}
		end, err := batch.advanceManeuver(sc, path.From, nil, nil)
		if err != nil || end.X != path.To.X || sc.Areas[len(sc.Areas)-1].Center.X != path.To.X || passenger != "" && sc.Tokens[passenger].X != path.To.X || passenger == "" && len(batch.changed) == 0 {
			b.Fatal("incomplete group movement", end.X, len(batch.changed), err)
		}
		batch.rollback()
	}
	b.ReportMetric(float64(sc.npcWork.AuraPairs)/float64(b.N), "pairs/op")
	b.ReportMetric(float64(sc.npcWork.AuraContacts)/float64(b.N), "contacts/op")
}
