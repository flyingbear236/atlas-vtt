package server

import (
	"runtime"
	"runtime/metrics"
	"time"
)

type npcMeasurements struct {
	Direct, Widenings, CacheHits, BudgetStops, Blocked, SearchUS, LongestUS uint64
	PacketBytes, Events, LateEvents                                         uint64
	AreaReplans                                                             uint64
}

// OS-specific samplers return cumulative process CPU, including other
// campaigns. No implied attribution to this scene or individual NPCs.
var npcProcessCPU = func() float64 { return -1 }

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
	floor := currentFloorForPeer(p, sc)
	nodes, edges, segments := 0, 0, 0
	if o := sc.Floors[floor].Obstacles; o != nil {
		segments = len(o.Segments)
	}
	if g := sc.npcNav[floor]; g != nil && g.key == npcGeometry(ss, sc, floor) {
		nodes, edges = len(g.nodes), len(g.edges)
	}
	mem := []metrics.Sample{{Name: "/memory/classes/heap/objects:bytes"}, {Name: "/gc/cycles/total:gc-cycles"}, {Name: "/gc/heap/allocs:bytes"}}
	metrics.Read(mem)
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
	s.send(p, map[string]any{
		"type": "npcDiagnostics", "sceneId": sc.ID, "floorId": floor, "diagnosticNonce": c.DiagnosticNonce, "at": now.UnixMilli(),
		"work": sc.npcWork, "nav": sc.npcWork.npcMeasurements, "nodes": nodes, "edges": edges, "segments": segments, "paused": sc.npcPause(ss) != "",
		"fov": sc.ObstacleSettings.FieldOfView, "fog": sc.ObstacleSettings.FogOfWar,
		"routes": len(sc.npcRoutes), "scheduled": len(sc.npcPending), "tokens": len(sc.Tokens), "clients": clients, "areas": len(sc.Areas),
		"cpu": npcProcessCPU(), "cores": runtime.GOMAXPROCS(0), "heap": mem[0].Value.Uint64(), "gc": mem[1].Value.Uint64(), "alloc": mem[2].Value.Uint64(),
		"db": db, "wsIn": p.wsIn, "wsOut": p.wsOut, "npcOut": p.npcOut, "queued": queued,
	})
}
