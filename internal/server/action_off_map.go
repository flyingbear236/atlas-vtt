package server

import "slices"

func unplacedActionCharacter(ss *Session, cid string) bool {
	c, exists := ss.CharacterInstances[cid]
	return exists && len(ss.characterReferences[cid]) == 0 &&
		slices.ContainsFunc(c.UnplacedOwnerIDs, func(id string) bool {
			member := ss.Members[id]
			return member != nil && !member.Revoked
		})
}

func controlsUnplacedActionCharacter(ss *Session, member *Member, cid string) bool {
	return member != nil && !member.Revoked && unplacedActionCharacter(ss, cid) &&
		(memberIsGM(member) || slices.Contains(ss.CharacterInstances[cid].UnplacedOwnerIDs, member.ID))
}

func actionOffMap(ss *Session, scene *Scene, plan compiledAction, req ActionExecutionRequest) bool {
	return scene != nil && scene.Published && ss.CombatSceneID != scene.ID &&
		plan.movement == nil && plan.spatialPolicy.disabled && !plan.spatial() && plan.selector == "select(character)" &&
		req.ActorTokenID == "" && req.TargetTokenID == "" && req.Point == nil &&
		req.Target != nil && req.Target.ItemID == "" && req.Target.ElementID == "" && req.Target.DoorID == "" && req.Target.FloorID == "" &&
		unplacedActionCharacter(ss, req.CharacterID) && unplacedActionCharacter(ss, req.Target.CharacterID)
}
