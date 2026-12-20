package server

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"log/slog"
	"path/filepath"
	"slices"
	"time"
)

type fogRecipient struct {
	p      *peer
	sub    *fogSubscription
	region SceneRegion
}

func (s *Server) fogManifest() map[string]fogManifest {
	live := map[string]fogManifest{}
	for _, ss := range s.sessions {
		for _, scene := range ss.Scenes {
			if scene.Fog == nil {
				continue
			}
			m := fogManifest{*scene.Fog, ss.ID, map[string]bool{}}
			for floor := range scene.Floors {
				m.floors[floor] = true
			}
			live[m.grid.ID] = m
		}
	}
	return live
}

func (fs *fogStore) load(key string, now time.Time) (*fogData, error) {
	if d := fs.loaded[key]; d != nil {
		d.used = now
		return d, nil
	}
	if _, ok := fs.live[key]; !ok {
		return nil, errors.New("stale fog grid")
	}
	if fs.resident+fs.counts[key] > fogResidentLimit || len(fs.loaded) >= 128 {
		return nil, errors.New("fog memory limit")
	}
	if fs.residentDetail+fs.detailCounts[key] > fogResidentDetailLimit {
		return nil, errors.New("fog resident detail limit")
	}
	if now.Before(fs.retry[key]) {
		return nil, errors.New("fog file read delayed")
	}
	d := &fogData{sheets: map[fogAudience]fogSheet{}, used: now}
	if err := fs.read(key, d); err != nil {
		fs.retry[key] = now.Add(persistenceFlushInterval)
		return nil, err
	}
	if fs.residentDetail+d.detailBytes > fogResidentDetailLimit ||
		fs.detailUsage[fs.live[key].campaign]-fs.detailCounts[key]+d.detailBytes > fogCampaignDetailLimit {
		return nil, errors.New("fog detail storage limit")
	}
	delete(fs.retry, key)
	fs.loaded[key] = d
	fs.resident += d.count
	fs.residentDetail += d.detailBytes
	fs.recount(key, d.count, d.detailBytes)
	return d, nil
}

func (fs *fogStore) observe(o fogObservation, now time.Time) (fogRevealResult, error) {
	a := o.audience
	key := a.grid.ID
	m := fs.live[key]
	if !m.floors[a.floor] || m.grid != a.grid {
		return fogRevealResult{}, nil
	}
	d, err := fs.load(key, now)
	if err != nil {
		return fogRevealResult{}, err
	}
	sheet := d.sheets[a]
	if sheet == nil {
		sheet = fogSheet{}
	}
	budget := fogRevealBudget{
		tiles:       fogResidentLimit - fs.resident,
		detailBytes: min(fogResidentDetailLimit-fs.residentDetail, fogFloorDetailLimit-d.floorDetails[a]),
	}
	if !a.preview {
		budget.tiles = min(budget.tiles, fogSceneLimit-d.count, fogCampaignLimit-fs.usage[m.campaign])
		budget.detailBytes = min(budget.detailBytes, fogSceneDetailLimit-d.detailBytes, fogCampaignDetailLimit-fs.detailUsage[m.campaign])
	}
	result := sheet.reveal(o, budget, fs.version)
	if result.added > 0 {
		d.sheets[a] = sheet
		fs.resident += result.added
	}
	if result.detailDelta != 0 {
		if d.floorDetails == nil {
			d.floorDetails = make(map[fogAudience]int)
		}
		d.floorDetails[a] += result.detailDelta
		if d.floorDetails[a] == 0 {
			delete(d.floorDetails, a)
		}
		fs.residentDetail += result.detailDelta
	}
	if !a.preview && result.changed {
		d.dirty = true
		d.count += result.added
		d.detailBytes += result.detailDelta
		if result.added != 0 || result.detailDelta != 0 {
			fs.recount(key, d.count, d.detailBytes)
		}
	}
	if result.limited {
		return result, errors.New("fog work or storage limit")
	}
	return result, nil
}

// An independent, ordered side stream. Complete replacement tiles are
// idempotent. Congestion postpones delivery and merges newer versions.
const fogPacketLimit = 16 << 10

func (s *Server) sendFog(r fogRecipient, d *fogData, floor string) bool {
	a := r.sub.audience
	a.floor = floor
	sheet := d.sheets[a]
	sent := r.sub.sent[floor]
	if sent == nil {
		sent = make(map[fogCoord]uint64)
		r.sub.sent[floor] = sent
	}
	span := a.grid.Step * 64
	var pending []fogCoord
	for c, b := range sheet {
		if sent[c] == b.version {
			continue
		}
		x, y := float64(c.X)*span, float64(c.Y)*span
		if x > r.region.Right || y > r.region.Bottom || x+span < r.region.Left || y+span < r.region.Top {
			continue
		}
		pending = append(pending, c)
	}
	if len(pending) == 0 {
		return false
	}
	// Continue after the last tile sent, wrapping once. A frequently updated
	// tile cannot keep older discoveries behind it in the queue.
	slices.SortFunc(pending, compareFogCoords)
	start := 0
	if cursor, ok := r.sub.cursor[floor]; ok {
		start, _ = slices.BinarySearchFunc(pending, cursor, compareFogCoords)
		if start < len(pending) && pending[start] == cursor {
			start++
		}
	}
	if r.p.owner != nil {
		s = r.p.owner
	}
	if !s.mu.TryLock() {
		return true
	}
	defer s.mu.Unlock()
	p := r.p
	if !s.peers[p] || p.invalidated || p.fog != r.sub || p.region == nil || p.member.Revoked || p.playerPreview != a.preview || s.stopping {
		return false
	}
	if *p.region != r.region || len(p.out) >= min(4, cap(p.out)) {
		return true
	}
	message := map[string]any{"type": "fogPatch", "sceneId": p.sceneID, "floorId": a.floor, "viewFloor": r.sub.audience.floor, "grid": a.grid.ID, "previewRevision": p.previewRevision, "tiles": []fogTile{}}
	envelope, _ := json.Marshal(message)
	bytes := len(envelope)
	tiles := make([]fogTile, 0, min(16, len(pending)))
	for i := 0; i < cap(tiles); i++ {
		coord := pending[(start+i)%len(pending)]
		block := sheet[coord]
		// 80 bytes cover both signed coordinates, field names and separators.
		size := 80 + base64.StdEncoding.EncodedLen(512) + base64.StdEncoding.EncodedLen(len(block.detail))
		if bytes+size > fogPacketLimit {
			break
		}
		tiles = append(tiles, block.tile(coord))
		bytes += size
	}
	if len(tiles) == 0 {
		return false
	}
	message["tiles"] = tiles
	if !p.enqueue(message) {
		return true
	}
	for _, t := range tiles {
		sent[t.fogCoord] = sheet[t.fogCoord].version
	}
	if r.sub.cursor == nil {
		r.sub.cursor = make(map[string]fogCoord)
	}
	r.sub.cursor[floor] = tiles[len(tiles)-1].fogCoord
	return len(tiles) < len(pending)
}

func (fs *fogStore) flush(now time.Time, active map[fogAudience]bool) error {
	var problems []error
	for key, d := range fs.loaded {
		for a, sheet := range d.sheets {
			if a.preview && !active[a] {
				fs.releaseSheet(d, a, sheet)
			}
		}
		if d.dirty {
			if err := fs.write(key, d); err != nil {
				problems = append(problems, err)
				continue
			}
		}
		if now.Sub(d.used) > 30*time.Second && !fogInUse(key, active) {
			fs.resident -= d.count
			fs.residentDetail -= d.detailBytes
			delete(fs.loaded, key)
		}
	}
	return errors.Join(problems...)
}

func fogInUse(key string, active map[fogAudience]bool) bool {
	for a := range active {
		if a.grid.ID == key {
			return true
		}
	}
	return false
}

func (s *Server) runFog() error {
	fs := fogStore{dir: filepath.Join(s.root, "fog"), loaded: map[string]*fogData{}}
	ticker := time.NewTicker(80 * time.Millisecond)
	defer ticker.Stop()
	nextSave := time.Now().Add(persistenceFlushInterval)
	var nextWarning time.Time
	var observations, queuePeak int
	var observationTime time.Duration
	var boundaryCells, vectors, masks, detailLOS, limited int
	more := false
	var revision uint64
	var requests <-chan fogSnapshotRequest
	if s.hub != nil {
		requests = s.hub.fogSnapshots
	}
	for {
		var now time.Time
		select {
		case now = <-ticker.C:
		case req := <-requests:
			req.reply <- fs.snapshot(s.hub, req)
			continue
		}
		var sources []*Server
		stop := false
		if s.hub == nil {
			sources = []*Server{s}
			s.mu.Lock()
			stop = s.stopping
			s.mu.Unlock()
		} else {
			stop = s.hub.fogStop.Load()
			for _, a := range s.hub.actors() {
				sources = append(sources, a.local)
			}
		}
		save := stop || !now.Before(nextSave)
		var q fogQueue
		var recipients []fogRecipient
		active := map[fogAudience]bool{}
		busy := map[string]bool{}
		for _, local := range sources {
			if stop {
				local.mu.Lock()
			} else if !local.mu.TryLock() {
				if local.actor != nil {
					busy[local.actor.id] = true
				}
				continue
			}
			pending := local.fog
			local.fog = fogQueue{}
			q.cleanup = q.cleanup || pending.cleanup
			q.refresh = q.refresh || pending.refresh
			q.overloaded = q.overloaded || pending.overloaded
			q.pending = append(q.pending, pending.pending...)
			if save || more || pending.refresh || pending.cleanup || len(pending.pending) > 0 || fs.live == nil {
				recipients = local.fogRecipients(recipients, active)
			}
			local.mu.Unlock()
		}
		var manifest map[string]fogManifest
		if s.hub != nil {
			current := s.hub.fogRevision.Load()
			if revision != current || fs.live == nil {
				manifest = s.hub.fogManifest()
				revision = current
			}
		} else if q.cleanup || fs.live == nil {
			s.mu.Lock()
			manifest = s.fogManifest()
			s.mu.Unlock()
		}
		if save && len(busy) > 0 {
			for key, d := range fs.loaded {
				if busy[fs.live[key].campaign] {
					for a := range d.sheets {
						active[a] = true
					}
				}
			}
		}
		retry := more && len(busy) != 0
		if !save && !more && !q.refresh && !q.cleanup && len(q.pending) == 0 && manifest == nil {
			continue
		}
		fs.version++
		var issue error
		affected := map[string]bool{}
		if manifest != nil {
			if s.hub != nil {
				s.hub.fogInstall.Lock()
				if revision != s.hub.fogRevision.Load() {
					revision = s.hub.fogRevision.Load()
					manifest = s.hub.fogManifest()
				}
			}
			issue = fs.reconcile(manifest)
			if s.hub != nil {
				s.hub.fogInstall.Unlock()
			}
		}
		if q.overloaded {
			issue = errors.Join(issue, errors.New("fog queue limit"))
		}
		measure := s.diag != nil && s.diag.Enabled(slog.LevelDebug) && len(q.pending) > 0
		var started time.Time
		if measure {
			started = time.Now()
			queuePeak = max(queuePeak, len(q.pending))
			observations += len(q.pending)
		}
		for _, o := range q.pending {
			result, err := fs.observe(o, now)
			if measure {
				boundaryCells += result.boundaryCells
				vectors += result.vectors
				masks += result.masks
				detailLOS += result.detailLOS
				if result.limited {
					limited++
				}
			}
			if err != nil {
				issue = err
				affected[fs.live[o.audience.grid.ID].campaign] = true
			} else if q.overloaded {
				affected[fs.live[o.audience.grid.ID].campaign] = true
			}
		}
		if measure {
			observationTime += time.Since(started)
		}
		more = retry
		if !stop {
			for _, r := range recipients {
				d, err := fs.load(r.sub.audience.grid.ID, now)
				if err != nil {
					issue = err
					affected[fs.live[r.sub.audience.grid.ID].campaign] = true
					continue
				}
				if s.sendFog(r, d, r.sub.audience.floor) {
					more = true
				}
				if r.sub.other != "" && s.sendFog(r, d, r.sub.other) {
					more = true
				}
			}
		}
		if save {
			nextSave = now.Add(persistenceFlushInterval)
			if err := fs.flush(now, active); err != nil {
				issue = errors.Join(issue, err)
				for key, d := range fs.loaded {
					if d.dirty {
						affected[fs.live[key].campaign] = true
					}
				}
			}
			if observations > 0 {
				s.diagnostic(slog.LevelDebug, "fog.observations", "count", observations,
					"duration", observationTime, "queue_peak", queuePeak, "resident_detail_bytes", fs.residentDetail,
					"boundary_cells", boundaryCells, "vector_updates", vectors, "mask_updates", masks, "detail_los", detailLOS, "limited", limited)
				observations, queuePeak, observationTime = 0, 0, 0
				boundaryCells, vectors, masks, detailLOS, limited = 0, 0, 0, 0, 0
			}
		}
		if stop {
			return issue
		}
		if issue != nil && !now.Before(nextWarning) {
			nextWarning = now.Add(time.Minute)
			s.diagnostic(slog.LevelWarn, "fog.degraded", "reason", issue.Error())
			for _, local := range sources {
				if !local.mu.TryLock() {
					continue
				}

				for p := range local.peers {
					if affected[p.session] && memberIsGM(p.member) && len(p.out) < min(4, cap(p.out)) {
						local.send(p, map[string]string{"type": "error", "message": "Не удалось обновить часть разведки. Проверьте лимиты и хранилище тумана войны."})
					}
				}
				local.mu.Unlock()
			}
		}
	}
}

func (s *Server) fogRecipients(recipients []fogRecipient, active map[fogAudience]bool) []fogRecipient {
	for p := range s.peers {
		if p.member == nil || p.member.Revoked || p.fog == nil && !p.playerPreview {
			continue
		}
		ss := s.sessions[p.session]
		if ss == nil {
			continue
		}
		scene := ss.Scenes[p.sceneID]
		if !sceneVisible(scene, p.member) || !scene.ObstacleSettings.FieldOfView || !scene.ObstacleSettings.FogOfWar || !peerUsesPlayerProjection(p) || scene.Fog == nil {
			continue
		}
		// Toggling fog off, or waiting for the viewport after a projection
		// change, must not discard this preview's temporary discoveries.
		if p.playerPreview {
			for floor := range scene.Floors {
				active[fogAudience{grid: *scene.Fog, viewer: p.previewAssetKey, floor: floor, preview: true}] = true
			}
		}
		if p.fog == nil || p.region == nil || *scene.Fog != p.fog.audience.grid || p.previewFogDisabled {
			continue
		}
		active[p.fog.audience] = true
		recipients = append(recipients, fogRecipient{p, p.fog, *p.region})
	}

	return recipients
}

func (h *campaignHub) fogManifest() map[string]fogManifest {
	h.mu.Lock()
	snapshots := make([]*map[string]fogManifest, 0, len(h.slots))
	for _, slot := range h.slots {
		snapshots = append(snapshots, slot.fog.Load())
	}
	h.mu.Unlock()
	live := map[string]fogManifest{}
	for _, snapshot := range snapshots {
		for id, m := range *snapshot {
			live[id] = m
		}
	}
	return live
}
