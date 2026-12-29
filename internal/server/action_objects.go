package server

import (
	"errors"
	"maps"

	defs "planar/internal/definition"
)

// Only existing numeric attributes of the selected instance can change.
// The action must be enabled in that object's reactions, even for the GM.
func (r *actionExecution) objectField(id string, path []string) (defs.StatValue, savedFieldWriter, error) {
	if len(path) != 2 || path[0] != "object" || r.objectInteraction == nil {
		return defs.StatValue{}, nil, errActionTargetRejected
	}
	if _, ok := r.objectInteraction.Reactions[r.result.ActionID]; !ok {
		return defs.StatValue{}, nil, errActionTargetRejected
	}
	e := r.plan.object
	if e == nil {
		next := r.session.Scenes[r.plan.SceneID].Elements[id]
		interaction := *r.objectInteraction
		interaction.Attributes = maps.Clone(interaction.Attributes)
		next.Interaction = &interaction
		e = &next
	}
	before, err := tomlStatValue(e.Interaction.Attributes[path[1]], defs.StatTypeNumber)
	if err != nil {
		return defs.StatValue{}, nil, errActionTargetRejected
	}
	return before, func(v defs.StatValue) error {
		e.Interaction.Attributes[path[1]] = v.Interface()
		r.plan.object = e
		return validateObjectAttributes(e.Interaction.Attributes)
	}, nil
}

// Share the existing derived source index. A scene object can never collide
// with an inventory item or character identifier.
func anchorKey(scene, element string) string { return "\x00" + scene + "\x00" + element }

func intactAnchor(e SceneElement, key string) bool {
	if !activeObject(e) {
		return false
	}
	v, err := exprScalar(e.Interaction.Attributes[key])
	return err == nil && v.typ == exprNumber && v.num.Sign() > 0
}

func (r *actionExecution) bindObjectAnchor(sc *Scene, link *movementLinkAddress, key string) error {
	if r.callContext == nil || r.callContext.parent == nil {
		return errActionTargetRejected
	}
	req := r.callContext.parent.Request
	if req.Target == nil || req.Target.ElementID == "" {
		return errActionTargetRejected
	}
	e := sc.Elements[req.Target.ElementID]
	if e.FloorID != sc.Tokens[link.Source].FloorID || !intactAnchor(e, key) || !sc.ensureRuntime().elementPublic(e) {
		return errActionTargetRejected
	}
	if _, ok := e.Interaction.Reactions[req.ActionID]; !ok {
		return errActionTargetRejected
	}
	if len(r.session.effectLinks[anchorKey(sc.ID, e.ID)]) != 0 {
		return errActionTargetRejected
	}
	link.ElementID = e.ID
	return nil
}

func (r *actionExecution) releaseBrokenAnchors(e SceneElement) {
	for recipient := range r.session.effectLinks[anchorKey(r.plan.SceneID, e.ID)] {
		r.clearTimedEffects(recipient, func(effect TimedEffect) bool {
			a := effect.MovementLink
			if a == nil || a.Scene != r.plan.SceneID || a.ElementID != e.ID {
				return false
			}
			rule := r.session.movementLinkRule(effect)
			return rule == nil || !intactAnchor(e, rule.anchor)
		})
	}
}

var errAnchorEdit = errors.New("Объект удерживает цель. Сначала снимите захват или разрушьте объект действием")

// An editor mutation cannot resolve gameplay effects or leave one orphaned.
func (ss *Session) validAnchorEdit(sc *Scene, id string, next SceneElement) bool {
	if len(ss.effectLinks) == 0 {
		return true
	}
	for recipient := range ss.effectLinks[anchorKey(sc.ID, id)] {
		for _, effect := range ss.CharacterInstances[recipient].TimedEffects {
			a := effect.MovementLink
			if a == nil || a.Scene != sc.ID || a.ElementID != id {
				continue
			}
			rule := ss.movementLinkRule(effect)
			if rule == nil || next.FloorID != sc.Elements[id].FloorID || !intactAnchor(next, rule.anchor) {
				return false
			}
		}
	}
	return true
}
