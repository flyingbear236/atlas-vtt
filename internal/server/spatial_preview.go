package server

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"planar/internal/board"
	defs "planar/internal/definition"
	"planar/internal/rulesource"
	"planar/web"
)

var areaPalette = func() map[string]string {
	data, err := web.Files.ReadFile("rules/palette.json")
	var colors map[string]string
	if err != nil || json.Unmarshal(data, &colors) != nil || colors["warm"] == "" {
		panic("invalid area palette")
	}
	return colors
}()
var defaultAreaColor = areaPalette["warm"]

func validAreaColor(color string) bool {
	for _, hex := range areaPalette {
		if strings.EqualFold(color, hex) {
			return true
		}
	}
	return false
}

func definitionTags(f map[string]any) ([]string, error) {
	var tags []string
	if raw, ok := f["tags"]; ok {
		var err error
		tags, err = rulesource.Strings(raw, "tags", false)
		if err != nil || len(tags) > defs.MaxTagsPerAction {
			return nil, fmt.Errorf("tags must contain up to %d identifiers", defs.MaxTagsPerAction)
		}
		for i, t := range tags {
			if defs.ValidateID(t) != nil || slices.Contains(tags[:i], t) {
				return nil, fmt.Errorf("invalid or duplicate tag %q", t)
			}
		}
	}
	if raw, ok := f["primary_tag"]; ok {
		tag, ok := raw.(string)
		if !ok || !slices.Contains(tags, tag) {
			return nil, fmt.Errorf("primary_tag must belong to tags")
		}
	}
	return tags, nil
}

func primaryTag(def *defs.RulesetFields) string {
	if def == nil {
		return ""
	}
	f := def.Values()
	if tag, ok := f["primary_tag"].(string); ok {
		return tag
	}
	if tags, ok := f["tags"].([]any); ok && len(tags) > 0 {
		tag, _ := tags[0].(string)
		return tag
	}
	return ""
}

type effectPreview struct {
	Membership     bool   `json:"membership,omitempty"`
	Text           string `json:"text"`
	PrimaryTag     string `json:"primaryTag,omitempty"`
	ArtworkAssetID string `json:"artworkAssetId,omitempty"`
	Category       string `json:"category,omitempty"`
}

func (ss *Session) previewEffect(id, text, category string, duration *int64, player bool) effectPreview {
	def := ss.Ruleset.Registry.Effects[id]
	var fields map[string]any
	if def != nil {
		fields = def.Values()
		if text == "" {
			text, _ = fields["preview_text"].(string)
		}
	}
	if text != "" {
		text = defs.PreviewText(text, fields, duration)
	} else if id == board.StandardLedgeEffectID {
		text = "Спуск с высокого уступа"
	} else {
		text, _ = fields["name"].(string)
	}
	if text == "" {
		text = "Модификатор"
	}
	if player && text == "???" {
		return effectPreview{Text: text, Category: category, PrimaryTag: "effect.unknown"}
	}
	return effectPreview{Text: text, Category: category, PrimaryTag: primaryTag(def), ArtworkAssetID: ss.EffectArtwork[id]}
}

// The wire representation contains presentation only. The client can filter by
// event and category without learning the effect ID or the other variables.
type spatialPreview struct {
	Name   string          `json:"name,omitempty"`
	Move   []effectPreview `json:"move,omitempty"`
	Action []effectPreview `json:"action,omitempty"`
}

func (ss *Session) spatialPreview(name string, refs *[]board.CrossingEffect, actor, target *[]string, move, action, player bool) spatialPreview {
	v := spatialPreview{Name: name}
	if refs != nil {
		for _, r := range *refs {
			if move && r.Event == "move" {
				v.Move = append(v.Move, ss.previewEffect(r.Effect, r.PreviewText, "", r.Duration, player))
			}
			if action && r.Event == "action" {
				v.Action = append(v.Action, ss.previewEffect(r.Effect, r.PreviewText, r.Category, r.Duration, player))
			}
		}
	}
	if action {
		for _, ids := range []*[]string{actor, target} {
			if ids == nil {
				continue
			}
			for _, id := range *ids {
				v.Action = append(v.Action, ss.previewEffect(id, "", "", nil, player))
			}
		}
	}
	return v
}

func obstacleName(presets *board.CompiledObstaclePresets, segment board.ObstacleSegment) string {
	if presets != nil {
		if name := presets.Values[segment.PresetID].Name; name != "" {
			return name
		}
	}
	switch segment.Kind {
	case "wall":
		return "Стена"
	case "door":
		return "Дверь"
	case "window":
		return "Стекло"
	}
	return "Препятствие"
}

// Replace the set on every projection. Only IDs already sent to this peer
// qualify, and a thumbnail request never has to project the scene again.
type previewArtwork map[string]bool

func (art *previewArtwork) add(v spatialPreview) {
	for _, entries := range [][]effectPreview{v.Move, v.Action} {
		for _, e := range entries {
			if e.ArtworkAssetID != "" {
				if *art == nil {
					*art = previewArtwork{}
				}
				(*art)[e.ArtworkAssetID] = true
			}
		}
	}
}

func (p *peer) trackActionHints(hints []publicActionEdge) []publicActionEdge {
	if p != nil {
		p.wallArtwork = nil
		for _, edge := range hints {
			if edge.Policy != nil {
				p.wallArtwork.add(edge.Policy.spatialPreview)
			}
		}
	}
	return hints
}
