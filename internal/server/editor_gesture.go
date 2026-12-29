package server

import (
	"encoding/json"
	"errors"
	"maps"
	"sort"
	"time"

	"planar/internal/raster"
)

// The outbox keeps one command. Chunks exist only on its connection, have
// no receipts of their own and never reach the campaign until complete.
type editorChunk struct {
	ID    string `json:"id"`
	Part  int    `json:"part"`
	Count int    `json:"count"`
	Data  []byte `json:"data"`
}
type editorAssembly struct {
	id          string
	count, next int
	data        []byte
	until       time.Time
}

const maxGestureBytes = 2 << 20

func (a *editorAssembly) accept(c *Command, now time.Time) (bool, error) {
	x := c.EditorChunk
	if x == nil || x.ID == "" || len(x.ID) > 100 || x.Count < 1 || x.Count > 512 || len(x.Data) == 0 || len(x.Data) > 10<<10 || c.wireBytes > 12<<10 {
		return false, errEditConflict
	}
	if x.Part == 0 {
		*a = editorAssembly{id: x.ID, count: x.Count, until: now.Add(20 * time.Second)}
	}
	if now.After(a.until) || x.ID != a.id || x.Count != a.count || x.Part != a.next || len(a.data)+len(x.Data) > maxGestureBytes {
		*a = editorAssembly{}
		return false, errEditConflict
	}
	a.data = append(a.data, x.Data...)
	a.next++
	if a.next < a.count {
		return false, nil
	}
	raw := a.data
	*a = editorAssembly{}
	var final Command
	if err := json.Unmarshal(raw, &final); err != nil || final.EditorChunk != nil {
		return false, errEditConflict
	}
	generation := (final.Type == "generationQuery" || final.Type == "brushSave" || final.Type == "wardrobeApply") && len(raw) <= 128<<10
	if (final.Seq == 0) != (final.Type == "generationQuery") ||
		(!generation && final.Type != "patchObstacles" && final.Type != "editorElements" &&
			!(final.Type == "npcSpawn" && final.NPCSpawn != nil && len(final.NPCSpawn.Placements) > 0 && len(final.NPCSpawn.Placements) <= maxNPCRoutesPerScene)) {
		return false, errEditConflict
	}
	final.assembled = true
	*c = final
	return true, nil
}

type elementEdit struct {
	Operation string           `json:"operation"`
	ID        string           `json:"id"`
	FloorID   string           `json:"floorId,omitempty"`
	LayerID   string           `json:"layerId,omitempty"`
	TargetID  string           `json:"targetId,omitempty"`
	After     bool             `json:"after,omitempty"`
	Transform raster.Transform `json:"transform,omitempty"`
	ZOrder    int              `json:"zOrder,omitempty"`
	Opacity   float64          `json:"opacity,omitempty"`
}

func editElements(ss *Session, sc *Scene, items []elementEdit, b *changeBuilder) (func(), []string, error) {
	if len(items) == 0 || len(items) > 8192 {
		return nil, nil, errEditConflict
	}
	if len(items) == 1 && items[0].Operation == "elementInsert" {
		return insertElement(sc, items[0], b)
	}
	before := map[string]SceneElement{}
	var files []string
	for _, item := range items {
		v, ok := sc.Elements[item.ID]
		if groundItem(v) != nil {
			return nil, nil, errGroundEdit
		}
		if !ok || before[item.ID].ID != "" {
			return nil, nil, errEditConflict
		}
		before[item.ID] = v
		switch item.Operation {
		case "elementCreate":
			if !validTransform(item.Transform) {
				return nil, nil, errEditConflict
			}
			files = append(files, v.AssetID)
			files = append(files, objectMediaIDs(v.Interaction)...)
		case "elementTransform":
			if v.Locked || !validTransform(item.Transform) {
				return nil, nil, errors.New("Элемент заблокирован или преобразование недопустимо")
			}
		case "elementUpdate":
			if item.Opacity < 0 || item.Opacity > 1 {
				return nil, nil, errEditConflict
			}
		case "elementDelete":
			if !ss.validAnchorEdit(sc, item.ID, SceneElement{}) {
				return nil, nil, errAnchorEdit
			}
			files = append(files, v.AssetID)
			files = append(files, objectMediaIDs(v.Interaction)...)
		default:
			return nil, nil, errEditConflict
		}
	}
	var added []string
	for _, item := range items {
		old := before[item.ID]
		v := old
		key := changeKey{SceneID: sc.ID, Entity: "element", ID: item.ID}
		switch item.Operation {
		case "elementCreate":
			v.ID = id()
			v.ZOrder = item.ZOrder
			v.Transform = item.Transform
			key.ID = v.ID
			added = append(added, v.ID)
			sc.Elements[v.ID] = v
			b.record(key, nil, false, v, true)
			continue
		case "elementDelete":
			delete(sc.Elements, item.ID)
			b.record(key, old, true, nil, false)
			continue
		case "elementTransform":
			v.Transform = item.Transform
		case "elementUpdate":
			v.Opacity = item.Opacity
		}
		sc.Elements[item.ID] = v
		b.recordObjectFields(key, old, v)
	}
	return func() {
		maps.Copy(sc.Elements, before)
		for _, key := range added {
			delete(sc.Elements, key)
		}
	}, files, b.err
}

// Insert in tree order. A dense interval has no integer midpoint, so make
// room only up to the nearest free slot above it in the same history entry.
func insertElement(sc *Scene, item elementEdit, b *changeBuilder) (func(), []string, error) {
	v, ok := sc.Elements[item.ID]
	if groundItem(v) != nil {
		return nil, nil, errGroundEdit
	}
	layer := sc.Layers[item.LayerID]
	if !ok || layer.Kind != layerKindVisual || layer.FloorID != item.FloorID {
		return nil, nil, errEditConflict
	}
	var rows []SceneElement
	for _, e := range sc.Elements {
		if e.LayerID == layer.ID && e.ID != v.ID {
			rows = append(rows, e)
		}
	}
	sort.Slice(rows, func(i, j int) bool {
		a, c := rows[i], rows[j]
		return a.ZOrder > c.ZOrder || a.ZOrder == c.ZOrder && a.ID < c.ID
	})
	at := 0
	if item.TargetID != "" {
		for at < len(rows) && rows[at].ID != item.TargetID {
			at++
		}
		if at == len(rows) {
			return nil, nil, errEditConflict
		}
		if item.After {
			at++
		}
	} else {
		// Old outboxes retain only the rounded-up midpoint.
		for at < len(rows) && rows[at].ZOrder >= item.ZOrder {
			at++
		}
	}
	v.LayerID, v.FloorID = layer.ID, layer.FloorID
	if at < len(rows) {
		v.ZOrder = rows[at].ZOrder + 1
	} else if at > 0 {
		v.ZOrder = rows[at-1].ZOrder - 1
	} else {
		v.ZOrder = 0
	}
	before := map[string]SceneElement{}
	apply := func(e SceneElement) {
		old := sc.Elements[e.ID]
		if old == e {
			return
		}
		before[e.ID] = old
		sc.Elements[e.ID] = e
		b.recordObjectFields(changeKey{SceneID: sc.ID, Entity: "element", ID: e.ID}, old, e)
	}
	apply(v)
	z := v.ZOrder
	for i := at - 1; i >= 0 && rows[i].ZOrder <= z; i-- {
		z++
		rows[i].ZOrder = z
		apply(rows[i])
	}
	return func() { maps.Copy(sc.Elements, before) }, nil, b.err
}
