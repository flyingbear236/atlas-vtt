package server

import (
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Card keys use the catalogue namespaces p:, c: and b:.
// An explicit empty path overrides an author's default with the root.
type bestiaryPlacement struct {
	Path string `json:"path"`
}
type bestiaryFolders struct {
	Hidden   map[string]bool              `json:"hidden,omitempty"`
	Revision uint64                       `json:"revision"`
	Dirs     map[string]bool              `json:"dirs,omitempty"`
	Items    map[string]bestiaryPlacement `json:"items,omitempty"`
}
type bestiaryOperation struct {
	SceneID   string   `json:"sceneId"`
	Revision  uint64   `json:"revision"`
	Registry  uint64   `json:"registry"`
	Tab       string   `json:"tab"`
	Operation string   `json:"operation"`
	Path      string   `json:"path"`
	Target    string   `json:"target"`
	IDs       []string `json:"ids"`
}

const bestiaryEdit = "bestiaryFolders"

func validBestiaryPath(p string) bool {
	if p == "" {
		return true
	}
	if len(p) > 512 || !utf8.ValidString(p) || strings.Count(p, "/") >= 12 || strings.Contains(p, "\\") || strings.IndexFunc(p, unicode.IsControl) >= 0 {
		return false
	}
	for _, part := range strings.Split(p, "/") {
		if part == "" || part == "." || part == ".." || strings.TrimSpace(part) != part || utf8.RuneCountInString(part) > 80 {
			return false
		}
	}
	return true
}
func (f bestiaryFolders) validate() error {
	if len(f.Dirs) > 4096 || len(f.Items) > 40000 {
		return errors.New("Превышен лимит папок или карточек в разделе «Персонажи»")
	}
	valid := func(k string) bool { return len(k) > 2 && (strings.HasPrefix(k, "p:") || strings.HasPrefix(k, "c:")) }
	for k, v := range f.Dirs {
		if !v || !valid(k) || !validBestiaryPath(k[2:]) {
			return errors.New("Некорректная папка в разделе «Персонажи»")
		}
	}
	for k, v := range f.Items {
		if !(valid(k) || len(k) > 2 && strings.HasPrefix(k, "b:")) || len(k) > 1026 || !validBestiaryPath(v.Path) {
			return errors.New("Некорректное размещение в разделе «Персонажи»")
		}
	}
	return nil
}
func (f bestiaryFolders) clone() bestiaryFolders {
	next := bestiaryFolders{Revision: f.Revision + 1, Dirs: map[string]bool{}, Items: map[string]bestiaryPlacement{}}
	next.Hidden = maps.Clone(f.Hidden)
	maps.Copy(next.Dirs, f.Dirs)
	maps.Copy(next.Items, f.Items)
	return next
}
func (f bestiaryFolders) path(key string, preset CharacterPresetDefinition) string {
	if entry, ok := f.Items[key]; ok {
		return entry.Path
	}
	if preset.Source != nil {
		p, _ := preset.Source.Values()["folder"].(string)
		return p
	}
	return ""
}
func (ss *Session) changeBestiary(req bestiaryOperation, registry EffectiveRegistry) (bestiaryFolders, error) {
	old := ss.Bestiary
	fail := func(msg string) (bestiaryFolders, error) { return old, errors.New(msg) }
	prefix := "p:"
	unified := req.Tab == "collection"
	if req.Tab == "away" {
		prefix = "c:"
	} else if !unified && req.Tab != "presets" {
		return fail("Неизвестный каталог")
	}
	if !validBestiaryPath(req.Path) || !validBestiaryPath(req.Target) {
		return fail("Проверьте название и глубину папки")
	}
	next := old.clone()
	dirs := map[string]bool{"": true}
	addPath := func(p string) {
		for p != "" && !dirs[p] {
			dirs[p] = true
			p = mediaParent(p)
		}
	}
	for k := range old.Dirs {
		if unified || strings.HasPrefix(k, prefix) {
			addPath(k[2:])
		}
	}
	// Keep dormant overrides when a preset is temporarily absent or a saved
	// character is on the map. Renames must include those links as well.
	placements := map[string]string{}
	for k, v := range old.Items {
		if unified || strings.HasPrefix(k, prefix) {
			placements[k] = v.Path
		}
	}
	if prefix == "p:" {
		for id, p := range registry.Presets {
			placements[prefix+id] = old.path(prefix+id, p)
		}
	}
	for _, p := range placements {
		addPath(p)
	}
	switch req.Operation {
	case "move":
		if len(req.IDs) == 0 || len(req.IDs) > 20000 || !dirs[req.Target] {
			return fail("Папка или выделение недоступны")
		}
		for _, id := range req.IDs {
			key := prefix + id
			if unified {
				if len(id) <= 2 || (id[:2] != "p:" && id[:2] != "c:" && id[:2] != "b:") {
					return fail("Некорректный персонаж")
				}
				key, id = id, id[2:]
			}
			if strings.HasPrefix(key, "p:") {
				if _, ok := registry.Presets[id]; !ok {
					return fail("Шаблон недоступен")
				}
			} else if strings.HasPrefix(key, "b:") {
				if ss.Brushes[id].ID == "" {
					return fail("Кисть недоступна")
				}
			} else if !ss.CharacterInstances[id].Persistent {
				return fail("Персонаж не сохранён в кампании")
			}
			if placements[key] == req.Target {
				continue
			}
			if p := placements[key]; p != "" {
				next.Dirs[prefix+p] = true
			}
			next.Items[key] = bestiaryPlacement{req.Target}
		}
	case "create", "rename", "delete":
		if req.Operation != "delete" {
			if req.Target == "" || dirs[req.Target] || !dirs[mediaParent(req.Target)] {
				return fail("Папка уже существует или родительская папка недоступна")
			}
			next.Dirs[prefix+req.Target] = true
		}
		if req.Operation == "create" {
			break
		}
		if req.Path == "" || !dirs[req.Path] {
			return fail("Папка недоступна")
		}
		inside := func(p string) bool { return p == req.Path || strings.HasPrefix(p, req.Path+"/") }
		if req.Operation == "rename" && inside(req.Target) {
			return fail("Нельзя переместить папку в саму себя")
		}
		if parent := mediaParent(req.Path); parent != "" {
			next.Dirs[prefix+parent] = true
		}
		destination := func(path string) string {
			if req.Operation == "rename" {
				return req.Target + path[len(req.Path):]
			}
			if !unified {
				return ""
			}
			// Remove only the selected directory, retaining every nested level.
			return strings.TrimPrefix(mediaParent(req.Path)+path[len(req.Path):], "/")
		}
		for p := range dirs {
			if !inside(p) {
				continue
			}
			delete(next.Dirs, prefix+p)
			if unified {
				delete(next.Dirs, "c:"+p)
			}
			if dest := destination(p); dest != "" {
				next.Dirs[prefix+dest] = true
			}
		}
		for k, p := range placements {
			if !inside(p) {
				continue
			}
			next.Items[k] = bestiaryPlacement{destination(p)}
		}
	default:
		return fail("Неизвестная операция в разделе «Персонажи»")
	}
	return next, next.validate()
}

func (s *Server) editBestiaryFolders(w http.ResponseWriter, r *http.Request) {
	var req bestiaryOperation
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 2<<20)).Decode(&req) != nil {
		fail(w, 400, "Некорректная операция")
		return
	}
	s.campaignHTTP(w, r, func(w http.ResponseWriter) {
		ss, m := s.auth(r)
		if !memberIsGM(m) {
			fail(w, 403, "Нужны права ведущего")
			return
		}
		sc := ss.Scenes[req.SceneID]
		if sc == nil || s.stopping || ss.Bestiary.Revision != req.Revision || ss.RegistryRevision != req.Registry {
			fail(w, 409, "Список персонажей изменился. Повторите операцию")
			return
		}
		registry, err := MergeDefinitionRegistries(sessionRegistries(ss))
		if err != nil {
			fail(w, 500, "Не удалось открыть каталог")
			return
		}
		next, err := ss.changeBestiary(req, registry)
		if err != nil {
			fail(w, 400, err.Error())
			return
		}
		old := ss.Bestiary
		b := ss.editBuilder(sc, m.ID, Command{Type: bestiaryEdit}, "", "", sc.Revision)
		editMap(b, "bestiaryDirectory", old.Dirs, next.Dirs)
		editMap(b, "bestiaryPlacement", old.Items, next.Items)
		if len(b.set.Changes) > 0 {
			if err = ss.recordEdit(b, ""); err != nil {
				fail(w, 409, err.Error())
				return
			}
			ss.Bestiary = next
			b.set.After = currentChangeRevisions(ss, sc.ID)
			err = s.persistLocked(campaignWrite{ChangeSet: &b.set})
			ss.finishEdit(err == nil)
			if err != nil {
				ss.Bestiary = old
				fail(w, 500, "Не удалось сохранить папки")
				return
			}
			s.publishEdits(ss, sc.ID)
			s.publishBestiaryChanged(ss)
		}
		reply(w, map[string]any{"revision": ss.Bestiary.Revision})
	})
}

func (ss *Session) applyBestiaryEdit(scene string, changes []stateChange) (func(), error) {
	old := ss.Bestiary
	next := old.clone()
	for _, x := range changes {
		if x.Key.SceneID != scene {
			return nil, errEditConflict
		}
		var err error
		switch x.Key.Entity {
		case "bestiaryDirectory":
			err = editApply(next.Dirs, x)
		case "bestiaryPlacement":
			err = editApply(next.Items, x)
		default:
			return nil, errEditConflict
		}
		if err != nil {
			return nil, errEditConflict
		}
	}
	if next.validate() != nil {
		return nil, errEditConflict
	}
	ss.Bestiary = next
	return func() { ss.Bestiary = old }, nil
}

func (f bestiaryFolders) directories() []string { return slices.Sorted(maps.Keys(f.Dirs)) }
