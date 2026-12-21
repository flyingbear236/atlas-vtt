package server

import (
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	defs "planar/internal/definition"
)

// Names are scene-wide keys. Keep the legacy singular field readable until
// the actor's membership is actually edited.
func validNPCGroup(g string) bool {
	return utf8.RuneCountInString(g) <= 80 && !strings.Contains(g, ",") && defs.ValidateID(g) == nil
}
func validNPCGroups(groups []string, limit int) bool {
	if len(groups) > limit {
		return false
	}
	seen := make(map[string]bool, len(groups))
	for _, g := range groups {
		if !validNPCGroup(g) || seen[g] {
			return false
		}
		seen[g] = true
	}
	return true
}
func (p npcSettings) matches(groups []string) bool {
	if len(groups) == 0 {
		return true
	}
	if p.Group != "" && slices.Contains(groups, p.Group) {
		return true
	}
	for _, g := range p.Groups {
		if slices.Contains(groups, g) {
			return true
		}
	}
	return false
}
func (b *npcBehavior) groupNames() []string {
	seen := map[string]bool{}
	add := func(g string) {
		if g != "" {
			seen[g] = true
		}
	}
	for _, g := range b.Groups {
		add(g)
	}
	for _, a := range b.Actors {
		add(a.Settings.Group)
		for _, g := range a.Settings.Groups {
			add(g)
		}
	}
	for _, z := range b.Zones {
		for _, g := range z.Groups {
			add(g)
		}
	}
	return defs.SortedIDs(seen)
}
func (p *npcSettings) editGroups(add, remove []string) {
	groups := slices.Clone(p.Groups)
	if p.Group != "" && !slices.Contains(groups, p.Group) {
		groups = append(groups, p.Group)
	}
	p.Group = ""
	groups = slices.DeleteFunc(groups, func(g string) bool { return slices.Contains(remove, g) })
	for _, g := range add {
		if !slices.Contains(groups, g) {
			groups = append(groups, g)
		}
	}
	p.Groups = groups
}
func (b *npcBehavior) renameGroup(old, name string) error {
	if !validNPCGroup(name) || !slices.Contains(b.Groups, old) || slices.Contains(b.Groups, name) {
		return fmt.Errorf("Группа не найдена или новое название уже занято")
	}
	replace := func(list []string) []string {
		if slices.Contains(list, old) {
			list = slices.Clone(list)
			for i, g := range list {
				if g == old {
					list[i] = name
				}
			}
		}
		return list
	}
	b.Groups = replace(b.Groups)
	for id, a := range b.Actors {
		if a.Settings.Group == old {
			a.Settings.Group = name
		}
		a.Settings.Groups = replace(a.Settings.Groups)
		b.Actors[id] = a
	}
	for id, z := range b.Zones {
		z.Groups = replace(z.Groups)
		b.Zones[id] = z
	}
	return nil
}

type npcTemporarySettings struct {
	Count  int `json:"count"`
	Weight int `json:"weight"`
	Min    int `json:"min"`
	Max    int `json:"max"`
}

func (b *npcBehavior) temporarySettings() npcTemporarySettings {
	if b.Temporary != nil {
		return *b.Temporary
	}
	return npcTemporarySettings{5, 1, 30, 60}
}
