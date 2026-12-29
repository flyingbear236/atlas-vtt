package server

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	defs "planar/internal/definition"
	geom "planar/internal/geometry"
)

type movementLinkRule struct {
	anchor    string
	direction string
	maxMeters float64
	forced    string
	follow    bool
	capacity  int64
}

func (r movementLinkRule) summary() string {
	var parts []string
	if r.follow {
		parts = append(parts, "Следование за держателем. Самостоятельное перемещение недоступно")
	}
	switch r.direction {
	case "toward":
		parts = append(parts, "Движение только к источнику")
	case "away":
		parts = append(parts, "Движение без приближения к источнику")
	}
	if r.maxMeters != 0 {
		parts = append(parts, fmt.Sprintf("Дистанция до %g м", r.maxMeters))
	}
	switch r.forced {
	case "stop":
		parts = append(parts, "Действует при принудительном перемещении")
	case "break":
		parts = append(parts, "Принудительное нарушение снимает связь")
	}
	return strings.Join(parts, " · ")
}

// Keep the two map representatives chosen by the action. A second token for
// either character must neither inherit the restriction nor become its anchor.
type movementLinkAddress struct {
	ElementID string `json:"elementId,omitempty" toml:"element_id,omitempty"`
	AreaID    string `json:"areaId,omitempty" toml:"area_id,omitempty"`
	Scene     string `json:"scene"`
	Source    string `json:"source"`
	Recipient string `json:"recipient"`
}

func parseMovementLink(raw any) (*movementLinkRule, error) {
	fields, ok := raw.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("movement_link must be a table")
	}
	if err := defs.CheckStepFields(fields, "direction max_distance_m forced follow capacity anchor"); err != nil {
		return nil, err
	}
	rule := &movementLinkRule{}
	if raw, exists := fields["anchor"]; exists {
		rule.anchor, _ = raw.(string)
		if defs.ValidateID(rule.anchor) != nil {
			return nil, fmt.Errorf("movement_link.anchor requires an object attribute")
		}
	}
	if raw, ok := fields["direction"]; ok {
		rule.direction, _ = raw.(string)
		if rule.direction != "toward" && rule.direction != "away" {
			return nil, fmt.Errorf("movement_link.direction must be toward or away")
		}
	}
	if raw, ok := fields["max_distance_m"]; ok {
		switch v := raw.(type) {
		case int64:
			rule.maxMeters = float64(v)
		case float64:
			rule.maxMeters = v
		}
		if !geom.ValidNumber(rule.maxMeters) || rule.maxMeters <= 0 {
			return nil, fmt.Errorf("movement_link.max_distance_m must be positive")
		}
	}
	if raw, ok := fields["forced"]; ok {
		rule.forced, _ = raw.(string)
		if rule.forced != "ignore" && rule.forced != "stop" && rule.forced != "break" {
			return nil, fmt.Errorf("movement_link.forced must be ignore, stop or break")
		}
	}
	if raw, ok := fields["follow"]; ok {
		if rule.follow, ok = raw.(bool); !ok || !rule.follow {
			return nil, fmt.Errorf("movement_link.follow must be true")
		}
	}
	if raw, ok := fields["capacity"]; ok {
		if rule.capacity, ok = raw.(int64); !ok || rule.capacity <= 0 || !rule.follow {
			return nil, fmt.Errorf("movement_link.capacity requires follow and a positive integer")
		}
	}
	if !rule.follow && rule.direction == "" && rule.maxMeters == 0 {
		return nil, fmt.Errorf("movement_link requires follow, direction or max_distance_m")
	}
	return rule, nil
}

var (
	errLinkToward    = errors.New("Действующая связь разрешает только движение к источнику")
	errLinkAway      = errors.New("Действующая связь запрещает приближаться к источнику")
	errLinkRange     = errors.New("Действующая связь ограничивает дистанцию. Сократите путь или двигайтесь к источнику")
	errLinkScale     = errors.New("Действующая связь ограничивает дистанцию. ГМ должен задать масштаб сцены")
	errLinkTokens    = errors.New("Для пространственной связи нужны два токена на одном этаже")
	errLinkPassenger = errors.New("Токен следует за держателем. Сначала освободите его от связи")
	errLinkRoute     = errors.New("На пути недостаточно места для связанного перемещения")
	errLinkOccupied  = errors.New("У выбранной цели уже есть держатель")
	errLinkCycle     = errors.New("Связь образует замкнутую цепочку следования")
	errLinkCapacity  = errors.New("У держателя нет свободного места для этой связи")
	errLinkRelease   = errors.New("У выбранного участника нет подходящей связи для освобождения")
)

func isMovementLinkIssue(issue string) bool {
	return issue == errLinkToward.Error() || issue == errLinkAway.Error() ||
		issue == errLinkRange.Error() || issue == errLinkScale.Error() ||
		issue == errLinkPassenger.Error() || issue == errLinkRoute.Error()
}

func movementLinkTarget(scene *Scene, req ActionExecutionRequest) (movementLinkAddress, error) {
	if scene == nil || req.Target == nil {
		return movementLinkAddress{}, errLinkTokens
	}
	source, target := scene.Tokens[req.ActorTokenID], scene.Tokens[req.TargetTokenID]
	if source.ID == "" || target.ID == "" || source.CharacterInstanceID == target.CharacterInstanceID ||
		source.CharacterInstanceID != req.CharacterID || target.CharacterInstanceID != req.Target.CharacterID || source.FloorID != target.FloorID {
		return movementLinkAddress{}, errLinkTokens
	}
	return movementLinkAddress{Scene: scene.ID, Source: source.ID, Recipient: target.ID}, nil
}

// A straight segment's squared distance to the source is convex. Its
// derivative at the start/end detects a forbidden part even when the end
// by itself would pass. For placement, only the two actual poses matter.
func (r movementLinkRule) check(from, to, source geom.ScenePoint, scale float64, placement bool) error {
	if from == to {
		return nil
	}
	dx, dy := to.X-from.X, to.Y-from.Y
	x, y := from.X-source.X, from.Y-source.Y
	startSlope := x*dx + y*dy
	endSlope := startSlope + dx*dx + dy*dy
	if placement {
		difference := startSlope + endSlope
		startSlope, endSlope = difference, difference
	}
	const epsilon = 1e-9
	if r.direction == "toward" && endSlope > epsilon {
		return errLinkToward
	}
	if r.direction == "away" && startSlope < -epsilon {
		return errLinkAway
	}
	if r.maxMeters > 0 {
		if !geom.ValidNumber(scale) || scale <= 0 {
			return errLinkScale
		}
		start, end := math.Hypot(x, y), math.Hypot(to.X-source.X, to.Y-source.Y)
		if end*scale > r.maxMeters+epsilon && (start*scale <= r.maxMeters+epsilon || endSlope > epsilon) {
			return errLinkRange
		}
	}
	return nil
}

func (ss *Session) movementLinkRule(e TimedEffect) *movementLinkRule {
	if e.MovementLink == nil || ss.Ruleset.Registry.mechanics == nil {
		return nil
	}
	if def := ss.Ruleset.Registry.mechanics.effects[e.EffectID]; def != nil {
		return def.movementLink
	}
	return nil
}

func (ss *Session) hasFollowers(cid, scene, token string) bool {
	if len(ss.followersBySource[cid]) != 0 {
		for recipient := range ss.followersBySource[cid] {
			for _, e := range ss.CharacterInstances[recipient].TimedEffects {
				if rule := ss.movementLinkRule(e); e.Source.CharacterID == cid && rule != nil && rule.follow && e.MovementLink.AreaID == "" && e.activeAddressed() &&
					(scene == "" || e.MovementLink.Scene == scene && e.MovementLink.Source == token) {
					return true
				}
			}
		}
	}
	return false
}

func (ss *Session) movementLinkActive(cid string) bool {
	if ss.hasFollowers(cid, "", "") {
		return true
	}
	return len(ss.effectLinkSources[cid]) != 0 && slices.ContainsFunc(ss.CharacterInstances[cid].TimedEffects, func(e TimedEffect) bool {
		rule := ss.movementLinkRule(e)
		return rule != nil && (!rule.follow || e.activeAddressed())
	})
}

func (ss *Session) npcMovementLinked(scene *Scene, token Token) bool {
	return ss.hasFollowers(token.CharacterInstanceID, scene.ID, token.ID) ||
		len(ss.effectLinkSources[token.CharacterInstanceID]) != 0 && slices.ContainsFunc(ss.CharacterInstances[token.CharacterInstanceID].TimedEffects, func(e TimedEffect) bool {
			rule := ss.movementLinkRule(e)
			if rule == nil || rule.follow && !e.activeAddressed() || e.MovementLink.Scene != scene.ID || e.MovementLink.Recipient != token.ID {
				return false
			}
			source := e.linkSource(scene, time.Time{})
			return source.ID != "" && source.FloorID == token.FloorID && source.CharacterInstanceID == e.Source.CharacterID
		})
}

func (ss *Session) checkMovementLinks(scene *Scene, token Token, to geom.ScenePoint, cause string, at time.Time) error {
	if len(ss.effectLinkSources[token.CharacterInstanceID]) == 0 || auraPoint(token) == to {
		return nil
	}
	for _, e := range ss.CharacterInstances[token.CharacterInstanceID].TimedEffects {
		rule := ss.movementLinkRule(e)
		if rule == nil || e.MovementLink.Scene != scene.ID || e.MovementLink.Recipient != token.ID {
			continue
		}
		if rule.follow && (!e.activeAddressed() || cause == "follow") || cause != "" && cause != "walk" && rule.forced != "stop" {
			continue
		}
		source := e.linkSource(scene, at)
		if source.ID == "" || source.CharacterInstanceID != e.Source.CharacterID || source.FloorID != token.FloorID {
			continue
		}
		if rule.follow {
			return errLinkPassenger
		}
		if err := rule.check(auraPoint(token), to, auraPoint(source), scene.MapTools.Calibration.MetersPerUnit, cause == "place"); err != nil {
			return err
		}
	}
	return nil
}

// Use the existing effect index and transaction. Only the exact addressed
// grants are removed. A route candidate and an unpaid suffix cannot break a link.
func (b *effectClockBatch) reconcileMovementLinks(scene *Scene, old, next Token, cause string) error {
	ss := b.ss
	cid := old.CharacterInstanceID
	departed := old.FloorID != next.FloorID || cid != next.CharacterInstanceID || next.ID == ""
	forced := cause == "push" || cause == "pull" || cause == "place" || cause == "follow"
	if cid == "" || !departed && !forced {
		return nil
	}
	clear := func(recipient string, remove func(TimedEffect) bool) error {
		c := ss.CharacterInstances[recipient]
		updated := filterTimedEffects(c, remove)
		if len(updated.TimedEffects) == len(c.TimedEffects) {
			return nil
		}
		reg, err := b.areaRegistry()
		if err != nil {
			return err
		}
		updated, _, err = preserveResourceCurrents(c, reg, updated, reg, "")
		if err != nil {
			return err
		}
		b.stage(updated)
		b.markMechanical(recipient)
		return b.reconcileEffectSource(recipient)
	}
	if len(ss.effectLinkSources[cid]) != 0 {
		if err := clear(cid, func(e TimedEffect) bool {
			rule := ss.movementLinkRule(e)
			if rule == nil || e.MovementLink.Scene != scene.ID || e.MovementLink.Recipient != old.ID {
				return false
			}
			if departed {
				return true
			}
			if rule.forced != "break" || cause == "follow" && rule.follow {
				return false
			}
			source := e.linkSource(scene, b.clockTime)
			return source.ID != "" && source.FloorID == old.FloorID && source.CharacterInstanceID == e.Source.CharacterID &&
				(rule.follow && auraPoint(old) != auraPoint(next) ||
					rule.check(auraPoint(old), auraPoint(next), auraPoint(source), scene.MapTools.Calibration.MetersPerUnit, cause == "place") != nil)
		}); err != nil {
			return err
		}
	}
	if departed {
		for _, recipient := range defs.SortedIDs(ss.effectLinks[cid]) {
			if err := clear(recipient, func(e TimedEffect) bool {
				return e.MovementLink != nil && e.MovementLink.AreaID == "" && e.MovementLink.Scene == scene.ID && e.MovementLink.Source == old.ID && e.Source.CharacterID == cid
			}); err != nil {
				return err
			}
		}
	}
	return nil
}
