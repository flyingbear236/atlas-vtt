package server

import (
	"encoding/json"
	"errors"
)

// Filter inside SQLite so that a template never reads large histories or
// character bodies. The lists are constants, never interpolated user input.
func (m SnapshotMode) rowKinds() (string, error) {
	const common = "'" + campaignRow + "','" + sceneRow + "','" + floorRow + "','rules','toml','directories','media','lobbyAppearance','bestiary','brush','appearancePack','asset','itemArtwork','effectArtwork','element','layer','transition','segment','node'"
	const state = common + ",'member','memberMedia','character','source','token','progress','initiative','preparations','maneuver','areas','behavior','npcActor','npcZone','order','battle'"
	switch m {
	case SnapshotTemplate:
		return common, nil
	case SnapshotSavegame:
		return state, nil
	case SnapshotArchive:
		return state + ",'roll','rollOrder','action','editor','battleStep','archiveRecord'", nil
	default:
		return "", errors.New("unknown snapshot mode")
	}
}

type snapshotFields map[string]json.RawMessage

func (f snapshotFields) omit(names ...string) {
	for _, name := range names {
		delete(f, name)
	}
}

func (f snapshotFields) keep(names ...string) snapshotFields {
	result := snapshotFields{}
	for _, name := range names {
		if v, ok := f[name]; ok {
			result[name] = v
		}
	}
	return result
}

// Player IDs are local attribution and ownership references. An importer
// must bind them to authenticated destination members explicitly. No row
// here grants membership or GM permissions on the destination server.
func (s CampaignSnapshot) project(k rowKey, body []byte) ([]byte, error) {
	if k.kind == "bestiary" && s.Mode == SnapshotTemplate {
		var folders bestiaryFolders
		if err := json.Unmarshal(body, &folders); err != nil {
			return nil, err
		}
		for key := range folders.Items {
			if len(key) < 2 || key[:2] != "p:" && key[:2] != "b:" {
				delete(folders.Items, key)
			}
		}
		return json.Marshal(folders)
	}
	switch k.kind {
	case campaignRow, sceneRow, floorRow, "member", "action", "editor", "battleStep", "change", "maneuver", "battle", "asset":
	default:
		return body, nil
	}
	var f snapshotFields
	if err := json.Unmarshal(body, &f); err != nil {
		return nil, err
	}
	if f == nil {
		return body, nil
	}
	switch k.kind {
	case campaignRow:
		f = f.keep("id", "name", "cover", "campaignRevision", "libraryRevision", "registryRevision", "characterRevision", "rollRevision", "actionRevision",
			"visionVisual", "objectGlow", "resourceOverlays", "combatSettings", "movementPolicy", "simulation", "effectTimeDisabled", "realIntervalMs", "combatSceneId")
		if s.Mode == SnapshotTemplate {
			f.omit("combatSceneId", "actionRevision", "rollRevision", "characterRevision", "campaignRevision", "libraryRevision", "registryRevision")
		}
	case sceneRow:
		f.omit("tokens", "floors", "layers", "elements", "transitions", "initiative", "realtimeMoveEpoch")
		if s.Mode == SnapshotTemplate {
			f.omit("fog", "revision", "gameMs", "savedDecisions", "savedFears")
		}
	case floorRow:
		f.omit("editorDrafts", "areaDrafts", "obstacleDraft")
	case "member":
		f = f.keep("id", "name")
	case "asset":
		f.omit("tilePresence", "orphanSince")
	case "maneuver":
		f.omit("Client", "Sequence")
	case "battle":
		// Network epochs are regenerated on restoration. A pending combat
		// operation and its deadline survive even without the undo stack.
		f.omit("Context", "Epoch")
		if s.Mode == SnapshotSavegame {
			f = f.keep("Scene", "Open", "Entrance", "Deadline")
		}
	case "action":
		f.omit("stream", "seq", "digest")
	case "editor", "battleStep", "change":
		var cid string
		if err := json.Unmarshal(f["campaignId"], &cid); err != nil || cid != s.CampaignID {
			return nil, errors.New("mismatched snapshot history")
		}
		f.omit("stream", "seq", "digest", "LastCommand", "Size")
		var changes []stateChange
		if err := json.Unmarshal(f["changes"], &changes); err != nil {
			return nil, err
		}
		for i := range changes {
			x := &changes[i]
			for _, value := range []*json.RawMessage{&x.Before, &x.After} {
				if len(*value) == 0 {
					continue
				}
				var err error
				switch {
				case x.Key.Entity == "scene" && x.Key.Component == "maneuver":
					*value, err = s.project(rowKey{kind: "maneuver"}, *value)
				case x.Key.Entity == "editorFloor" && x.Key.Component == "":
					*value, err = s.project(rowKey{kind: floorRow}, *value)
				case x.Key.Entity == "editorScene" && x.Key.Component == "":
					*value, err = s.historicalScene(*value)
				}
				if err != nil {
					return nil, err
				}
			}
		}
		data, err := json.Marshal(changes)
		if err != nil {
			return nil, err
		}
		f["changes"] = data
	}
	return json.Marshal(f)
}

func (s CampaignSnapshot) historicalScene(body []byte) ([]byte, error) {
	var scene snapshotFields
	if err := json.Unmarshal(body, &scene); err != nil {
		return nil, err
	}
	if m := scene["maneuver"]; m != nil {
		data, err := s.project(rowKey{kind: "maneuver"}, m)
		if err != nil {
			return nil, err
		}
		scene["maneuver"] = data
	}
	if raw := scene["floors"]; raw != nil {
		var floors snapshotFields
		if err := json.Unmarshal(raw, &floors); err != nil {
			return nil, err
		}
		for id, floor := range floors {
			data, err := s.project(rowKey{kind: floorRow}, floor)
			if err != nil {
				return nil, err
			}
			floors[id] = data
		}
		data, err := json.Marshal(floors)
		if err != nil {
			return nil, err
		}
		scene["floors"] = data
	}
	return json.Marshal(scene)
}
