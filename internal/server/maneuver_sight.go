package server

import (
	"cmp"
	"math"
	"reflect"
	"slices"
	"time"

	geom "planar/internal/geometry"
	"planar/internal/raster"
)

// A report belongs to one committed command, not the saved unfinished route.
// Times are normalized only when the end of the executed prefix is known.
const (
	maxSightFaces  = 512
	maxSightEvents = 2048
	maxSightMasks  = 64
)

type sightPose struct {
	X       float64 `json:"x"`
	Y       float64 `json:"y"`
	Heading float64 `json:"heading"`
}

func observedPose(t Token) sightPose { return sightPose{t.X, t.Y, t.LookAngle} }

type sightEvent struct {
	Observer string    `json:"observer"`
	Target   string    `json:"target"`
	Start    float64   `json:"start"`
	End      float64   `json:"end"`
	First    sightPose `json:"first"`
	Last     sightPose `json:"last"`
	Face     int       `json:"face"`
}

type sightFace struct {
	Token   Token             `json:"token"`
	Display *CharacterDisplay `json:"display,omitempty"`
}

type sightMask struct {
	At     float64           `json:"at"`
	Points []geom.ScenePoint `json:"points"`
}

type sightLeg struct {
	pass       sightPass
	start, end float64
}

type sightReport struct {
	Mover      string                  `json:"mover"`
	Floor      string                  `json:"floorId"`
	Events     []sightEvent            `json:"events"`
	Faces      []sightFace             `json:"faces"`
	Cones      map[string]coneLens     `json:"cones,omitempty"`
	Assets     map[string]raster.Asset `json:"assets,omitempty"`
	Masks      []sightMask             `json:"masks,omitempty"`
	Live       map[string]bool         `json:"live,omitempty"`
	Limited    bool                    `json:"limited,omitempty"`
	Realtime   bool                    `json:"realtime,omitempty"`
	Autonomous bool                    `json:"autonomous,omitempty"`
	StepMS     int64                   `json:"stepMs,omitempty"`
	legs       []sightLeg
	needsMasks bool
	lastFace   map[string]int
	lastEvent  map[[2]string]int
}

type maneuverSight struct {
	fog          []fogObservation
	mover        string
	viewers      map[*peer]*sightReport
	start, end   float64
	registry     *EffectiveRegistry
	memory       map[memoryObserverKey]*observerMemory
	memoryEvents map[memoryObserverKey][]memoryChange
	realtime     bool
}

func (m *maneuverSight) markAutonomous() {
	if m != nil {
		for _, report := range m.viewers {
			report.Autonomous = true
		}
	}
}

func (s *Server) newManeuverSight(ss *Session, scene *Scene, mover Token) *maneuverSight {
	if !scene.ObstacleSettings.FieldOfView || mover.ID == "" {
		return nil
	}
	var result *maneuverSight
	for p := range s.peers {
		v := p.visionSent
		if p.session != ss.ID || p.sceneID != scene.ID || p.region == nil || !restrictedVision(v) || v.scene != scene || v.floorID != mover.FloorID || len(v.ids) == 0 ||
			!sceneVisible(scene, p.member) || !tokenVisibleToPeer(p, mover) {
			continue
		}
		if result == nil {
			result = &maneuverSight{mover: mover.ID, viewers: map[*peer]*sightReport{}, realtime: ss.CombatSceneID != scene.ID}
		}
		result.viewers[p] = &sightReport{Mover: mover.ID, Floor: mover.FloorID, Realtime: result.realtime, lastFace: map[string]int{}, lastEvent: map[[2]string]int{}}
	}
	return result
}

// Capture before applying consequences at this boundary. A resumed command
// starts with the new state and new geometry, never with preview candidates.
func (m *maneuverSight) record(ss *Session, scene *Scene, path auraPath, start, end float64) {
	if m == nil || end <= start || path.From.FloorID != path.To.FloorID || auraPoint(path.From) == auraPoint(path.To) && path.From.LookAngle == path.To.LookAngle {
		return
	}
	if m.end == 0 {
		m.start = start
	}
	m.end = end
	passes := map[string]sightPass{}
	fogRecorded := map[fogAudience]bool{}
	memoryEnabled := !visionVisualSettings(ss).MemoryDisabled
	regions := map[memoryObserverKey]SceneRegion{}
	if memoryEnabled {
		for p := range m.viewers {
			for _, id := range p.visionSent.ids {
				t := scene.Tokens[id]
				key := memoryKey(p, t)
				region := *p.region
				if other, ok := regions[key]; ok {
					region.Left, region.Top = min(region.Left, other.Left), min(region.Top, other.Top)
					region.Right, region.Bottom = max(region.Right, other.Right), max(region.Bottom, other.Bottom)
				}
				regions[key] = region
			}
		}
	}
	recorded := map[memoryObserverKey]bool{}
	for peer, report := range m.viewers {
		faces := map[string]int{}
		view := peer.visionSent
		firstFace := len(report.Faces)
		firstEvent := len(report.Events)
		for _, id := range view.ids {
			observer := scene.Tokens[id]
			if observer.ID == "" || observer.FloorID != path.From.FloorID {
				continue
			}
			if id != path.From.ID && (path.From.Hidden || path.From.Opacity <= 0) {
				continue
			}
			pass, ok := passes[id]
			if !ok {
				eye := auraPath{observer, observer}
				if id == path.From.ID {
					eye = path
				}
				pass = newSightPass(ss, scene, eye)
				passes[id] = pass
			}
			if pass.eye.key.scale <= 0 {
				continue
			}
			if id == path.From.ID && peer.fog != nil && !fogRecorded[peer.fog.audience] {
				fogRecorded[peer.fog.audience] = true
				m.sampleFog(peer.fog.audience, pass)
			}
			if memoryEnabled {
				key := memoryKey(peer, observer)
				if !recorded[key] {
					recorded[key] = true
					region := regions[key]
					m.recordMemory(scene, key, pass, path, &region, start, end)
				}
			}
			if report.Limited {
				continue
			}
			radius := min(maxVisionWorldRadius, pass.eye.key.lens.meters/pass.eye.key.scale)
			if id == path.From.ID {
				// Query a swept disk clipped to the loaded region, never the union of
				// endpoint FOVs. A turn in place still considers every azimuth.
				q := *peer.region
				q.Left = max(q.Left, min(path.From.X, path.To.X)-radius)
				q.Top = max(q.Top, min(path.From.Y, path.To.Y)-radius)
				q.Right = min(q.Right, max(path.From.X, path.To.X)+radius)
				q.Bottom = min(q.Bottom, max(path.From.Y, path.To.Y)+radius)
				if q.Right >= q.Left && q.Bottom >= q.Top {
					candidates := scene.ensureRuntime().query(q)
					slices.SortFunc(candidates, func(a, b Token) int { return cmp.Compare(a.ID, b.ID) })
					for _, t := range candidates {
						if t.FloorID != report.Floor || t.ID == id || t.Hidden || t.Opacity <= 0 || t.CharacterInstanceID == "" {
							continue
						}
						stationary := auraPath{t, t}
						if !nearSightPath(path, t, radius) {
							continue
						}
						report.capture(pass, stationary, peer, start, end, faces)
						if report.Limited {
							break
						}
					}
				}
				// With private geometry never send the wall index or clip a past view
				// against the final cone. Supply bounded contours for the accepted poses.
				if !m.realtime && visionVisualSettings(ss).CombatMoveMS > 0 {
					o := pass.eye.key.opacity
					report.legs = append(report.legs, sightLeg{pass, start, end})
					report.needsMasks = report.needsMasks || o.prediction == nil || peerUsesPlayerProjection(peer) && (scene.ObstacleSettings.StrictVisionPrediction || !o.publicPrediction)
				}
			} else if nearSightPath(path, observer, radius) && path.From.CharacterInstanceID != "" {
				report.capture(pass, path, peer, start, end, faces)
			}
		}
		if len(faces) == 0 {
			continue
		}
		if m.registry == nil {
			reg, err := MergeDefinitionRegistries(sessionRegistries(ss))
			if err != nil {
				delete(m.viewers, peer)
				continue
			}
			m.registry = &reg
		}
		// Freeze one ordinary viewer projection per boundary, before effects
		// change resources or appearance for the following segment.
		tokens := make(map[string]Token, len(faces))
		for i := firstFace; i < len(report.Faces); i++ {
			t := presentToken(ss, *m.registry, report.Faces[i].Token)
			// A player crossing the field of view can be absent at both endpoints.
			// Preserve the lens only for the already authorized playback interval.
			if peer.cones != nil && len(t.OwnerIDs) != 0 && !visionOwnToken(peer, t) && ss.effectiveTokenKind(t) == "character" && conesAllowed(ss, peer) {
				if report.Cones == nil {
					report.Cones = map[string]coneLens{}
				}
				if _, exists := report.Cones[t.ID]; !exists && len(report.Cones) < maxSightFaces && scene.MapTools.Calibration.MetersPerUnit > 0 {
					report.Cones[t.ID] = coneKey(ss, scene).lens(ss, t)
				}
			}
			t.OwnerIDs = nil
			report.Faces[i].Token = t
			tokens[t.ID] = t
			if asset, ok := ss.Assets[t.Asset]; ok {
				if report.Assets == nil {
					report.Assets = map[string]raster.Asset{}
				}
				report.Assets[t.Asset] = raster.PublicAsset(asset)
			}
		}
		displays := characterDisplaysForViewer(ss, *m.registry, tokens, peer.member, peer.playerPreview)
		for i := firstFace; i < len(report.Faces); i++ {
			if display, ok := displays[report.Faces[i].Token.CharacterInstanceID]; ok {
				report.Faces[i].Display = &display
			}
		}
		report.compact(firstFace, firstEvent, faces)
	}
}

func nearSightPath(path auraPath, t Token, r float64) bool {
	dx, dy := path.To.X-path.From.X, path.To.Y-path.From.Y
	x, y := t.X-path.From.X, t.Y-path.From.Y
	u := 0.
	if d := dx*dx + dy*dy; d > 0 {
		u = max(0, min(1, (x*dx+y*dy)/d))
	}
	return math.Hypot(x-u*dx, y-u*dy) <= r+1e-8
}

func (r *sightReport) capture(pass sightPass, target auraPath, p *peer, start, end float64, faces map[string]int) {
	spans := pass.intervals(target, p.region)
	if len(spans) == 0 {
		return
	}
	if r.Realtime && start == 0 && end == 1 && len(spans) == 1 && spans[0].Start == 0 && spans[0].End == 1 {
		// In union mode another eye may report a partial interval for
		// this same target. Keep the continuously visible sprite live.
		if r.Live == nil {
			r.Live = map[string]bool{}
		}
		r.Live[target.From.ID] = true
		return
	}
	id := target.From.ID
	face, ok := faces[id]
	if !ok {
		if len(faces) >= maxSightFaces {
			r.Limited = true
			return
		}
		// A stationary eye can keep a stationary target continuously live in
		// union mode. Still deliver the moving eye's individual observations.
		t := target.at(spans[0].Start)
		live := visionOwnToken(p, t)
		if id != r.Mover && !live {
			for i, eye := range p.visionSent.eyes {
				if p.visionSent.ids[i] != r.Mover && eye.seesTokenPoint(auraPoint(t)) {
					live = true
					break
				}
			}
		}
		if live {
			if r.Live == nil {
				r.Live = map[string]bool{}
			}
			r.Live[id] = true
		}
		face = len(r.Faces)
		r.Faces = append(r.Faces, sightFace{Token: t})
		faces[id] = face
	}
	progress := func(f float64) float64 {
		if f == 1 {
			return end
		}
		return start + (end-start)*f
	}
	for _, span := range spans {
		if len(r.Events) >= maxSightEvents*2 {
			r.Limited = true
			return
		}
		r.Events = append(r.Events, sightEvent{Observer: pass.observer.From.ID, Target: id, Face: face,
			Start: progress(span.Start), End: progress(span.End),
			First: observedPose(target.at(span.Start)), Last: observedPose(target.at(span.End))})
	}
}

// Fold consecutive observations before the next leg. Bound the number of
// presentations and intervals independently of neutral mechanical stops.
func (r *sightReport) compact(firstFace, firstEvent int, faces map[string]int) {
	out := r.Faces[:firstFace]
	for _, f := range r.Faces[firstFace:] {
		id := f.Token.ID
		if i, ok := r.lastFace[id]; ok {
			prev := out[i]
			prev.Token.X, prev.Token.Y, prev.Token.LookAngle = f.Token.X, f.Token.Y, f.Token.LookAngle
			if reflect.DeepEqual(prev, f) {
				faces[id] = i
				continue
			}
		}
		if len(out) >= maxSightFaces {
			r.Limited = true
			faces[id] = -1
			continue
		}
		faces[id] = len(out)
		r.lastFace[id] = len(out)
		out = append(out, f)
	}
	clear(r.Faces[len(out):])
	r.Faces = out
	events := r.Events[:firstEvent]
	for _, e := range r.Events[firstEvent:] {
		e.Face = faces[e.Target]
		if e.Face < 0 {
			continue
		}
		key := [2]string{e.Observer, e.Target}
		if i, ok := r.lastEvent[key]; ok && events[i].Face == e.Face && events[i].End == e.Start && events[i].Last == e.First {
			events[i].End, events[i].Last = e.End, e.Last
			continue
		}
		if len(events) >= maxSightEvents {
			r.Limited = true
			break
		}
		r.lastEvent[key] = len(events)
		events = append(events, e)
	}
	clear(r.Events[len(events):])
	r.Events = events
}

// Only the visual contour is sampled. Distribute its budget over the actual
// prefix (including a very early interruption), not over the proposed route.
func (r *sightReport) sampleMasks(start, end float64) {
	const steps = maxSightMasks / 2
	times := make([]float64, 0, maxSightMasks)
	for i := 0; i < steps; i++ {
		times = append(times, float64(i)/steps)
	}
	for _, e := range r.Events {
		if len(times) == maxSightMasks {
			break
		}
		if e.Observer == r.Mover && e.End > e.Start && e.End-e.Start < 1.0/steps {
			times = append(times, (e.Start+e.End)/2)
		}
	}
	slices.Sort(times)
	i := 0
	for _, at := range slices.Compact(times) {
		f := start + at*(end-start)
		for i+1 < len(r.legs) && f >= r.legs[i].end {
			i++
		}
		leg := r.legs[i]
		pass := leg.pass
		t := pass.observer.at(min(1, max(0, (f-leg.start)/(leg.end-leg.start))))
		eye := makeVisionEye(pass.ss, pass.scene, t, pass.eye.key.lens, pass.eye.key.opacity, 256)
		r.Masks = append(r.Masks, sightMask{at, eye.contour})
	}
}

func (m *maneuverSight) projection(p *peer) *sightReport {
	if m == nil || m.end <= m.start {
		return nil
	}
	r := m.viewers[p]
	if r == nil {
		return nil
	}
	// Even public geometry cannot reproduce a different lens or opacity
	// snapshot that was in force before a consequence at a boundary.
	if len(r.legs) > 0 && !r.needsMasks {
		pass := r.legs[0].pass
		t := pass.scene.Tokens[r.Mover]
		lens := resolveVisionLens(pass.ss, t.CharacterInstanceID)
		opacity := pass.scene.opacityGeometry(r.Floor, pass.ss.Ruleset.obstaclePlan)
		for _, leg := range r.legs {
			key := leg.pass.eye.key
			if key.lens != lens || key.opacity != opacity {
				r.needsMasks = true
				break
			}
		}
	}
	if len(r.Events) == 0 && !r.needsMasks {
		return nil
	}
	delete(m.viewers, p)
	normalize := func(v float64) float64 { return min(1, max(0, (v-m.start)/(m.end-m.start))) }
	for i := range r.Events {
		e := &r.Events[i]
		e.Start, e.End = normalize(e.Start), normalize(e.End)
	}
	if r.needsMasks && !r.Limited {
		r.sampleMasks(m.start, m.end)
	}
	r.legs, r.lastFace, r.lastEvent = nil, nil, nil
	slices.SortStableFunc(r.Events, func(a, b sightEvent) int {
		if n := cmp.Compare(a.Start, b.Start); n != 0 {
			return n
		}
		if n := cmp.Compare(a.Observer, b.Observer); n != 0 {
			return n
		}
		return cmp.Compare(a.Target, b.Target)
	})
	p.sightArtwork = sightArtwork{}
	if len(r.Assets) > 0 {
		p.sightArtwork = sightArtwork{scene: p.sceneID, floor: r.Floor, observer: p.activeTokenID, preview: p.previewRevision, mode: peerVisionMode(p), until: time.Now().Add(10 * time.Second), ids: map[string]bool{}}
		for id := range r.Assets {
			p.sightArtwork.ids[id] = true
		}
	}
	return r
}

type sightArtwork struct {
	scene, floor, observer, mode string
	preview                      uint64
	until                        time.Time
	ids                          map[string]bool
}

func (p *peer) allowsSightAvatar(scene *Scene, asset string) bool {
	a := p.sightArtwork
	if !time.Now().Before(a.until) {
		p.sightArtwork = sightArtwork{}
		return false
	}
	return a.ids[asset] && scene != nil && scene.ID == a.scene && p.sceneID == a.scene &&
		p.floorID == a.floor && p.activeTokenID == a.observer && p.previewRevision == a.preview &&
		peerVisionMode(p) == a.mode && sceneVisible(scene, p.member)
}
