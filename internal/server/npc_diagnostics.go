package server

import (
	"runtime"
	"runtime/metrics"
	"time"
)

type npcMeasurements struct {
	Trips, TripLegs, FarLinks, RetainedTurns, BusyLegs                                 uint64
	ZoneResamples, GoalRejects, RegionRejects, OffsetPaths, RoundedTurns, OffsetChecks uint64
	NeighbourHits, Shots, PanicQueued, Escapes, PanicTrapped                           uint64
	Direct, Widenings, CacheHits, BudgetStops, Blocked, SearchUS, LongestUS            uint64
	PacketBytes, Events, LateEvents                                                    uint64
	AreaReplans                                                                        uint64
}

// Enqueue already knows the encoded size. Count each recipient once
// without serializing plans again for the monitor.
func (s *Server) sendNPCPacket(p *peer, sc *Scene, packet map[string]any) {
	before := p.wsOut
	s.send(p, packet)
	n := p.wsOut - before
	p.npcOut += n
	sc.npcWork.PacketBytes += n
}

func (s *Server) sendNPCDiagnostics(ss *Session, p *peer, c Command) {
	now := time.Now()
	sc := ss.Scenes[p.sceneID]
	if sc == nil || p.sceneID != c.SceneID || !memberIsGM(p.member) || peerUsesPlayerProjection(p) ||
		!previewContextMatches(p, c) || now.Sub(p.npcDiagnosticAt) < time.Second {
		return
	}
	p.npcDiagnosticAt = now
	samples := []metrics.Sample{{Name: "/memory/classes/heap/objects:bytes"}, {Name: "/gc/cycles/total:gc-cycles"}, {Name: "/gc/heap/allocs:bytes"}}
	metrics.Read(samples)
	mem := &runtime.MemStats{HeapAlloc: samples[0].Value.Uint64(), NumGC: uint32(samples[1].Value.Uint64()), TotalAlloc: samples[2].Value.Uint64()}
	cpu, _ := npcProcessUsage()
	packet := s.npcDiagnostics(ss, p, sc, now, mem, cpu)
	packet["type"], packet["diagnosticNonce"] = "npcDiagnostics", c.DiagnosticNonce
	s.send(p, packet)
}

func (s *Server) npcDiagnostics(ss *Session, p *peer, sc *Scene, now time.Time, mem *runtime.MemStats, cpu float64) map[string]any {
	floor := currentFloorForPeer(p, sc)
	nodes, edges, segments := 0, 0, 0
	if o := sc.Floors[floor].Obstacles; o != nil {
		segments = len(o.Segments)
	}
	if g := sc.npcNav[floor]; g != nil && g.key == npcGeometry(ss, sc, floor) {
		nodes, edges = len(g.nodes), g.edges.count
	}
	var db any
	if s.database != nil && s.database.writer != nil {
		w := s.database.writer
		db = map[string]any{"commits": w.commits.Load(), "bytes": w.payload.Load(), "commitUS": w.commitUS.Load(), "waitUS": w.waitUS.Load(), "errors": w.failures.Load(), "pending": len(w.queue)}
	}
	clients := 0
	for other := range s.peers {
		if other.session == ss.ID && other.sceneID == sc.ID {
			clients++
		}
	}
	var queued int64
	if p.queuedBytes != nil {
		queued = p.queuedBytes.Load()
	}
	var schedulerWakes, effectWakes uint64
	if a := s.actor; a != nil {
		schedulerWakes, effectWakes = a.schedulerWakes, a.effectWakes
	}
	return map[string]any{
		"campaignSchedulerWakes": schedulerWakes, "campaignEffectWakes": effectWakes,
		"sceneId": sc.ID, "floorId": floor, "at": now.UnixMilli(),
		"work": sc.npcWork, "nav": sc.npcWork.npcMeasurements, "nodes": nodes, "edges": edges, "segments": segments, "paused": sc.npcPause(ss) != "",
		"fov": sc.ObstacleSettings.FieldOfView, "fog": sc.ObstacleSettings.FogOfWar,
		"routes": len(sc.npcRoutes), "scheduled": len(sc.npcPending), "tokens": len(sc.Tokens), "clients": clients, "areas": len(sc.Areas),
		"cpu": cpu, "cores": runtime.GOMAXPROCS(0), "heap": mem.HeapAlloc, "gc": mem.NumGC, "alloc": mem.TotalAlloc,
		"db": db, "wsIn": p.wsIn, "wsOut": p.wsOut, "npcOut": p.npcOut, "queued": queued,
	}
}
