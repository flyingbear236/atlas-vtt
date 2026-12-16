package server

import (
	"slices"
	"time"
)

const staleMotionIssue = "Управление токеном изменилось. Начните движение заново"
const motionLifetime = 5 * time.Second

// Elapsed is relative to the gesture, never an epoch or a gameplay clock.
type motionInput struct {
	Gesture uint64 `json:"gesture"`
	Index   uint64 `json:"index"`
	Elapsed int64  `json:"elapsed"`
	Base    uint64 `json:"base"`
}

type motionStamp struct {
	Stream   uint64 `json:"stream"`
	Index    uint64 `json:"index"`
	Time     int64  `json:"time"`
	First    int64  `json:"first"`
	Accepted int64  `json:"accepted"`
	Final    bool   `json:"final,omitempty"`
	Own      bool   `json:"own,omitempty"`
}

// One immutable last sample per recently moved token. No peer references,
// history, persisted data or dependence on the observer's playback speed.
type manualMotion struct {
	stamp                             motionStamp
	source, client, member, floor     string
	epoch, transition, gesture, since uint64
	started, at                       time.Time
	elapsed                           int64
	step                              int64
	x, y, angle                       float64
}

func (m manualMotion) matches(scene *Scene, t Token) bool {
	return m.epoch == scene.RealtimeMoveEpoch && m.transition == t.TransitionRevision &&
		m.floor == t.FloorID && m.x == t.X && m.y == t.Y && m.angle == t.LookAngle
}

func (scene *Scene) staleMotion(p *peer, c Command) bool {
	in := c.Motion
	if in.Gesture == 0 || in.Index == 0 || in.Gesture >= 1<<53 || in.Index >= 1<<53 || c.Client == "" || len(c.Client) > 80 {
		return true
	}
	if r := scene.npcRoutes[c.Token.ID]; r != nil && r.index >= 0 && (in.Base < r.manualBase || in.Base > scene.Revision) {
		return true
	}
	m, ok := scene.motions[c.Token.ID]
	if !ok || !m.matches(scene, scene.Tokens[c.Token.ID]) {
		return false
	}
	if !m.sameInput(p, c) {
		// In-flight samples from before a takeover cannot reclaim the token.
		return in.Base < m.since || in.Base > scene.Revision
	}
	if in.Gesture != m.gesture {
		return in.Gesture < m.gesture
	}
	return m.stamp.Final || in.Index <= m.stamp.Index
}

// A persisted final can be the first message after reconnecting. Its gesture
// still belongs to the same receipt stream, even though the socket changed.
func (m manualMotion) sameInput(p *peer, c Command) bool {
	if m.client != c.Client || m.member != p.member.ID {
		return false
	}
	return m.source == p.motionSource || c.Seq > 0 && !m.stamp.Final && c.Motion.Gesture == m.gesture && c.Motion.Index > m.stamp.Index
}

func (scene *Scene) recordMotion(p *peer, c Command, old, t Token, kind string, combat, changed, stopped bool, now time.Time) bool {
	if combat || kind == "delete" || old.FloorID != t.FloorID || old.TransitionRevision != t.TransitionRevision ||
		old.CharacterInstanceID != t.CharacterInstanceID || !slices.Equal(old.OwnerIDs, t.OwnerIDs) {
		delete(scene.motions, t.ID)
		return false
	}
	in := c.Motion
	final := c.Type == "final" || c.Type == "visionDirectionFinal"
	if in == nil || c.AdministrativeMove || (!final && c.Type != "move" && c.Type != "visionDirectionPreview") {
		if old.X != t.X || old.Y != t.Y || old.LookAngle != t.LookAngle {
			delete(scene.motions, t.ID)
		}
		return false
	}
	m, ok := scene.motions[t.ID]
	sameSource := ok && m.matches(scene, old) && m.sameInput(p, c)
	continuing := sameSource && m.gesture == in.Gesture && !m.stamp.Final
	if !changed && (!final || !continuing) {
		return false
	}
	if p.motionSource == "" {
		p.motionSource = id()
	}
	if !changed {
		m.source = p.motionSource
		m.stamp.Final, m.stamp.Index = true, in.Index
		m.stamp.Accepted, m.at = now.UnixMilli(), now
		scene.motions[t.ID] = m
		return true
	}
	// Bound both individual intervals and accumulated lead/lag. Equal source
	// ticks (coarse clocks) get a small server-derived interval. A pause or
	// an implausible clock starts a new presentation segment at this pose.
	elapsed := max(int64(0), min(in.Elapsed, int64(1<<53-1)))
	step, gap := elapsed-m.elapsed, now.Sub(m.at).Milliseconds()
	if step == 0 {
		step = min(gap, int64(100))
		if step < 1 {
			step = 60
		}
	}
	drift := m.stamp.Time + step - now.Sub(m.started).Milliseconds()
	if !continuing || step < 1 || step > 600 || gap > 900 || drift < -750 || drift > 750 {
		first := int64(60)
		if !continuing && in.Index == 1 && elapsed > 0 && elapsed <= 150 {
			first = elapsed
		}
		m.stamp = motionStamp{Stream: scene.Revision, First: first}
		step = first
		m.started = now
	} else {
		m.stamp.Time += step
	}
	if !sameSource {
		m.since = scene.Revision
	}
	m.source, m.client, m.gesture = p.motionSource, c.Client, in.Gesture
	m.member = p.member.ID
	m.at, m.elapsed, m.step = now, elapsed, step
	m.stamp.Index, m.stamp.Accepted, m.stamp.Final = in.Index, now.UnixMilli(), final || stopped
	m.floor, m.transition, m.epoch = t.FloorID, t.TransitionRevision, scene.RealtimeMoveEpoch
	m.x, m.y, m.angle = t.X, t.Y, t.LookAngle
	if scene.motions == nil {
		scene.motions = make(map[string]manualMotion)
	}
	scene.motions[t.ID] = m
	return true
}

func (scene *Scene) motionFor(p *peer, t Token, now time.Time) (motionStamp, bool) {
	m, ok := scene.motions[t.ID]
	if !ok || !m.matches(scene, t) || now.Sub(m.at) > motionLifetime {
		return motionStamp{}, false
	}
	stamp := m.stamp
	stamp.Own = p != nil && m.source == p.motionSource
	return stamp, true
}

func (scene *Scene) projectMotions(message map[string]any, p *peer, tokens map[string]Token, now time.Time) {
	if len(scene.motions) == 0 {
		return
	}
	var stamps map[string]motionStamp
	for key, t := range tokens {
		if stamp, ok := scene.motionFor(p, t, now); ok {
			if stamps == nil {
				stamps = make(map[string]motionStamp)
			}
			stamps[key] = stamp
		}
	}
	if len(stamps) > 0 {
		message["motions"] = stamps
	}
}

func (s *Server) expireMotions(now time.Time) {
	for _, session := range s.sessions {
		for _, scene := range session.Scenes {
			for key, m := range scene.motions {
				if now.Sub(m.at) > motionLifetime {
					delete(scene.motions, key)
				}
			}
		}
	}
}
