package server

import (
	"errors"
	"math"
	"slices"

	"planar/internal/raster"
)

var errGroundEdit = errors.New("Это предмет из инвентаря. Сначала подберите его через вкладку «Инвентарь»")
var errItemBusy = errors.New("Сначала завершите действие или отмените резерв предмета")
var errItemLanding = errors.New("Нельзя положить предмет здесь. Нужен видимый слой на этаже токена")
var errThrowTarget = errors.New("Для броска нужны предмет и однозначная цель на карте")

func (r *actionExecution) throwDestination(req ActionExecutionRequest) (SceneElement, error) {
	sc := r.session.Scenes[r.plan.SceneID]
	if sc == nil || req.Target == nil || r.result.Source == nil {
		return SceneElement{}, errThrowTarget
	}
	token := req.TargetTokenID
	if token == "" {
		var buf [1]string
		ids := r.session.sceneTokensForCharacter(req.Target.CharacterID, sc.ID, buf[:0])
		if len(ids) != 1 {
			return SceneElement{}, errThrowTarget
		}
		token = ids[0]
	}
	t := sc.tokenAt(token, req.at)
	if t.ID == "" || t.CharacterInstanceID != req.Target.CharacterID || t.Hidden {
		return SceneElement{}, errThrowTarget
	}
	return itemOnGround(sc, t, InventoryItem{ObjectID: r.result.sourceObject}, r.registry)
}

func groundItem(e SceneElement) *InventoryItem {
	if e.Interaction == nil {
		return nil
	}
	return e.Interaction.Item
}

// A drop is a normal asset-free scene object. Only the server keeps its
// inventory record. Its scene ID addresses this particular placement once.
func itemOnGround(sc *Scene, t Token, item InventoryItem, reg EffectiveRegistry) (SceneElement, error) {
	floor := tokenFloorID(sc, t)
	size := max(1, t.Size/2)
	item.Equipped = false
	e := SceneElement{
		FloorID: floor, Visible: true, Opacity: 1, Locked: true,
		Name:        inventoryItemName(reg.Objects, item),
		Transform:   raster.Transform{X: t.X - size/2, Y: t.Y - size/2, Width: size, Height: size},
		Interaction: &ObjectInteraction{Item: &item, Hover: ObjectMessage{Text: "Подойдите и выберите «Подобрать» в инвентаре."}},
	}
	for _, layer := range orderedLayers(sc, floor) {
		if layer.Kind == layerKindVisual && layer.Visible && layer.Opacity > 0 {
			e.LayerID = layer.ID
		}
	}
	if t.ID == "" || sc.Floors[floor].Opacity <= 0 || !validTransform(e.Transform) || !sc.ensureRuntime().elementPublic(e) {
		return SceneElement{}, errItemLanding
	}
	return e, nil
}

// Object creation, removal and attribute edits participate in the same
// transaction and combat history as their inventory or action changes.
type objectChange struct {
	scene         *Scene
	before, after SceneElement
}

func (c *objectChange) apply() {
	sc := c.scene
	if c.after.ID != "" {
		sc.Elements[c.after.ID] = c.after
	} else {
		delete(sc.Elements, c.before.ID)
	}
	sc.Revision++
	sc.applyElementRuntimeChange(c.before, c.before.ID != "", c.after, c.after.ID != "")
}

func (c *objectChange) rollback() {
	if c.before.ID == "" {
		delete(c.scene.Elements, c.after.ID)
	} else {
		c.scene.Elements[c.before.ID] = c.before
	}
	c.scene.Revision--
	c.scene.runtime = nil
}

func (c *objectChange) record(b *changeBuilder) {
	k := changeKey{SceneID: c.scene.ID, Entity: "element", ID: c.before.ID}
	if c.before.ID != "" && c.after.ID != "" {
		k.Component = "interaction"
		b.record(k, c.before.Interaction, true, c.after.Interaction, true)
		return
	}
	if k.ID == "" {
		k.ID = c.after.ID
	}
	b.record(k, c.before, c.before.ID != "", c.after, c.after.ID != "")
}

func (c *objectChange) publish(s *Server, ss *Session) {
	s.publishElement(ss, c.scene.ID, c.before, c.before.ID != "", c.after, c.after.ID != "", false)
}

func detachItem(c *CharacterInstance, index int, rs RulesetSnapshot, reg EffectiveRegistry) InventoryItem {
	item := c.Inventory[index]
	retainStackHotkeys(c, item, rs, reg)
	c.forgetItemReactions(item.ID)
	c.Inventory = slices.Delete(c.Inventory, index, index+1)
	item.Equipped = false
	return item
}

func (ss *Session) itemBusy(cid, item, ownAction string) bool {
	for key, p := range ss.PendingActions {
		if key == ownAction {
			continue
		}
		for p != nil {
			if p.Help != nil {
				for _, opt := range p.Help.Options {
					if opt.Joined && opt.Character == cid && opt.SourceID == item {
						return true
					}
				}
			}
			if p.Request.CharacterID == cid && p.Request.SourceID == item {
				return true
			}
			if p.Call == nil {
				break
			}
			p = p.Call.Child
		}
	}
	if sc := ss.Scenes[ss.CombatSceneID]; sc != nil {
		for _, prep := range sc.Preparations {
			if prep.Request.CharacterID == cid && prep.Request.SourceID == item && len(prep.Reserved) > 0 {
				return true
			}
		}
	}
	return false
}

func (a actionAudience) itemReach(actor, target Token) error {
	sc := a.scene
	floor := tokenFloorID(sc, actor)
	if floor != tokenFloorID(sc, target) || math.Hypot(target.X-actor.X, target.Y-actor.Y) > actor.Size+target.Size/2 {
		return errors.New("Подойдите ближе на том же этаже")
	}
	if sc.obstacleIndex(sc.Floors[floor], a.session.Ruleset.obstaclePlan).blocks(auraPoint(actor), auraPoint(target)) {
		return errors.New("Между токеном и целью преграда")
	}
	return nil
}

func (m *characterMutation) moveItem(cmd Command, reg EffectiveRegistry) error {
	ss, p := m.session, m.requester
	unavailable := errors.New("Выберите свой доступный токен на текущем этаже")
	if p == nil || p.playerPreview || !previewContextMatches(p, cmd) || p.member.Revoked || cmd.Collection != nil ||
		cmd.SceneID != p.sceneID || ss.Scenes[p.sceneID] == nil || cmd.CharacterID == "" || cmd.Equipped != nil || cmd.ItemCount != 0 {
		return unavailable
	}
	a := audienceForActionAt(ss, p, cmd.at)
	sc := a.scene
	actor := sc.tokenAt(cmd.TokenID, a.at)
	if actor.ID == "" || actor.CharacterInstanceID != cmd.CharacterID || !peerCanControlToken(p, actor) || !a.seesTargetToken(actor) ||
		ss.inBattle(cmd.CharacterID) && sc.ID != ss.CombatSceneID {
		return unavailable
	}
	if !memberIsGM(p.member) && ss.inBattle(cmd.CharacterID) {
		if err := ss.tokenCombatError(sc, actor); err != nil {
			return err
		}
	}
	var item InventoryItem
	var to CharacterInstance
	switch cmd.ItemMove {
	case "take":
		e := sc.Elements[cmd.Element.ID]
		if cmd.ItemID != "" || cmd.TargetTokenID != "" || groundItem(e) == nil || !a.seesObjectOnFloor(e.ID) {
			return errors.New("Предмет уже подобран или недоступен")
		}
		x := e.Transform
		if err := a.itemReach(actor, Token{FloorID: e.FloorID, X: x.X + x.Width/2, Y: x.Y + x.Height/2}); err != nil {
			return err
		}
		item = *groundItem(e)
		to = ss.CharacterInstances[cmd.CharacterID]
		m.object = &objectChange{scene: sc, before: e}
	case "drop", "give":
		if cmd.ItemID == "" || cmd.Element.ID != "" || (cmd.ItemMove == "give") != (cmd.TargetTokenID != "") {
			return errors.New("Выберите один предмет и место назначения")
		}
		from := ownCharacterInventory(ss.CharacterInstances[cmd.CharacterID], reg)
		i := slices.IndexFunc(from.Inventory, func(v InventoryItem) bool { return v.ID == cmd.ItemID })
		if i < 0 {
			return errors.New("У персонажа уже нет этого предмета")
		}
		if ss.itemBusy(from.ID, cmd.ItemID, "") {
			return errItemBusy
		}
		item = detachItem(&from, i, ss.Ruleset, reg)
		if cmd.ItemMove == "give" {
			t := sc.tokenAt(cmd.TargetTokenID, a.at)
			if t.ID == "" || t.CharacterInstanceID == from.ID || !peerCanControlToken(p, t) || !a.seesTargetToken(t) ||
				ss.inBattle(t.CharacterInstanceID) && sc.ID != ss.CombatSceneID {
				return errors.New("Вручать напрямую можно только другому подконтрольному персонажу. Для другого игрока положите предмет на землю")
			}
			if err := a.itemReach(actor, t); err != nil {
				return err
			}
			to = ss.CharacterInstances[t.CharacterInstanceID]
		} else {
			e, err := itemOnGround(sc, actor, item, reg)
			if err != nil {
				return err
			}
			e.ID = id()
			m.object = &objectChange{scene: sc, after: e}
		}
		m.setInstance(from)
	default:
		return errors.New("Неизвестный способ переноса")
	}
	if cmd.ItemMove != "drop" {
		if to.ID == "" || reg.Objects[item.ObjectID] == nil {
			return errors.New("Получатель или определение предмета недоступны")
		}
		if cmd.ItemMove == "take" {
			if err := initializeItemResources(&item, reg.Objects[item.ObjectID]); err != nil {
				return err
			}
		}
		to = ownCharacterInventory(to, reg)
		if len(to.Inventory) >= 2000 {
			return errors.New("Инвентарь получателя заполнен")
		}
		// Preset IDs are local to a character. Never overwrite another
		// instance or let its hotkeys/reactions select the incoming item.
		if _, exists := findInventoryItem(to, item.ID); exists {
			item.ID = "item_" + id()
		}
		item.Equipped = false
		to.Inventory = append(to.Inventory, item)
		m.setInstance(to)
		if to.ID != cmd.CharacterID {
			if err := m.syncCollection(to.ID, false); err != nil {
				return err
			}
		}
	}
	m.resultCharacterID = cmd.CharacterID
	return nil
}
