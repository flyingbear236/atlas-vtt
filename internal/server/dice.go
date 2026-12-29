package server

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"planar/internal/dice"
)

type RollService struct {
	rng        dice.DiceRNG
	now        func() time.Time
	newEventID func() string
}

func NewRollService(rng dice.DiceRNG) *RollService {
	if rng == nil {
		rng = dice.CryptoDiceRNG{}
	}
	return &RollService{rng: rng, now: time.Now, newEventID: id}
}

type resolvedRoll struct {
	characterID   string
	characterName string
	count         int
	sides         int
	modifier      float64
	groups        []dice.DiceGroup
}

func (service *RollService) Execute(session *Session, sceneID string, member *Member, request dice.RollRequest) (dice.RollEvent, error) {
	if service == nil || service.rng == nil || service.now == nil || service.newEventID == nil {
		return dice.RollEvent{}, errors.New("roll service is not initialized")
	}
	if err := rejectServerOwnedRollFields(request); err != nil {
		return dice.RollEvent{}, err
	}
	if session == nil || member == nil {
		return dice.RollEvent{}, errors.New("roll requires a session member")
	}
	author := session.Members[member.ID]
	if author == nil {
		return dice.RollEvent{}, errors.New("roll author is not a session member")
	}
	scene := session.Scenes[sceneID]
	if scene == nil {
		return dice.RollEvent{}, fmt.Errorf("unknown scene %q", sceneID)
	}
	if !memberIsGM(author) && !scene.Published {
		return dice.RollEvent{}, errors.New("scene is not available")
	}

	resolved, err := resolveRoll(session, scene, author, request)
	if err != nil {
		return dice.RollEvent{}, err
	}
	groups := resolved.groups
	if len(groups) == 0 {
		groups = []dice.DiceGroup{{Count: resolved.count, Sides: resolved.sides}}
	}
	if err := dice.ValidateGroups(groups); err != nil {
		return dice.RollEvent{}, err
	}
	if err := dice.ValidateRollNumber("modifier", resolved.modifier); err != nil {
		return dice.RollEvent{}, err
	}
	minimum, maximum := resolved.modifier, resolved.modifier
	for _, group := range groups {
		minimum += float64(group.Count)
		maximum += float64(group.Count * group.Sides)
	}
	if err := dice.ValidateRollNumber("minimum total", minimum); err != nil {
		return dice.RollEvent{}, err
	}
	if err := dice.ValidateRollNumber("maximum total", maximum); err != nil {
		return dice.RollEvent{}, err
	}

	results := make([]int, 0)
	diceTotal := 0
	rolledGroups := make([]dice.DiceGroup, len(groups))
	for groupIndex, group := range groups {
		rolledGroups[groupIndex] = dice.DiceGroup{Count: group.Count, Sides: group.Sides, Results: make([]int, group.Count)}
		for index := range rolledGroups[groupIndex].Results {
			value, rollErr := service.rng.Intn(group.Sides)
			if rollErr != nil {
				return dice.RollEvent{}, fmt.Errorf("dice RNG: %w", rollErr)
			}
			if value < 0 || value >= group.Sides {
				return dice.RollEvent{}, fmt.Errorf("dice RNG returned %d outside [0,%d)", value, group.Sides)
			}
			rolledGroups[groupIndex].Results[index] = value + 1
			results = append(results, value+1)
			diceTotal += value + 1
		}
	}
	total := float64(diceTotal) + resolved.modifier
	if err := dice.ValidateRollNumber("total", total); err != nil {
		return dice.RollEvent{}, err
	}

	event := dice.RollEvent{
		ID: service.newEventID(), SceneID: sceneID, UserID: author.ID, AuthorName: author.Name,
		CharacterInstanceID: resolved.characterID, CharacterName: resolved.characterName,
		Count: resolved.count, Sides: resolved.sides, Results: results,
		Modifier: resolved.modifier, Total: total, Timestamp: service.now().UTC(),
	}
	if len(rolledGroups) == 1 {
		event.Count, event.Sides = rolledGroups[0].Count, rolledGroups[0].Sides
	} else {
		event.Count, event.Sides, event.Groups = 0, 0, rolledGroups
	}
	return event, nil
}

func rejectServerOwnedRollFields(request dice.RollRequest) error {
	if request.ID != "" || request.UserID != "" || request.AuthorName != "" || request.CharacterName != "" ||
		request.ActionName != "" || request.RollSpecName != "" || request.Results != nil || request.Modifier != nil ||
		request.Total != nil || request.Timestamp != nil {
		return errors.New("roll request contains server-owned fields")
	}
	for _, group := range request.Groups {
		if group.Results != nil {
			return errors.New("roll request contains server-owned group results")
		}
	}
	return nil
}

func resolveRoll(session *Session, scene *Scene, member *Member, request dice.RollRequest) (resolvedRoll, error) {
	if request.ActionID != "" || request.RollSpecID != "" {
		return resolvedRoll{}, errors.New(v04RollCommandIssue)
	}
	if len(request.Groups) > 0 {
		if request.Count != nil || request.Sides != nil {
			return resolvedRoll{}, errors.New("manual roll must use either groups or count and sides")
		}
		if err := dice.ValidateGroups(request.Groups); err != nil {
			return resolvedRoll{}, err
		}
	} else if request.Count == nil || request.Sides == nil {
		return resolvedRoll{}, errors.New("manual roll requires count and sides")
	}

	resolved := resolvedRoll{groups: request.Groups}
	if request.ManualModifier != nil {
		if err := dice.ValidateRollNumber("manual modifier", *request.ManualModifier); err != nil {
			return resolvedRoll{}, err
		}
		resolved.modifier = *request.ManualModifier
	}
	if len(request.Groups) == 0 {
		resolved.count, resolved.sides = *request.Count, *request.Sides
	}
	if request.CharacterInstanceID != "" {
		instance, exists := session.CharacterInstances[request.CharacterInstanceID]
		if !exists || !characterHasControllableToken(session, scene, member, request.CharacterInstanceID) {
			return resolvedRoll{}, errors.New("character has no accessible linked token in scene")
		}
		resolved.characterID = instance.ID
		if err := session.characterCombatError(scene, member, instance.ID); err != nil {
			return resolvedRoll{}, err
		}
		resolved.characterName = instance.Name
	}
	return resolved, nil
}

func rollRegistry(session *Session) (EffectiveRegistry, error) {
	registry, err := MergeDefinitionRegistries(sessionRegistries(session))
	if err != nil {
		return EffectiveRegistry{}, fmt.Errorf("definition registry: %w", err)
	}
	return registry, nil
}

func characterHasControllableToken(session *Session, scene *Scene, member *Member, characterID string) bool {
	for reference := range session.characterReferences[characterID] {
		if reference.SceneID != scene.ID {
			continue
		}
		token, exists := scene.Tokens[reference.TokenID]
		if exists && token.CharacterInstanceID == characterID && memberCanControlToken(member, token) {
			return true
		}
	}
	return false
}

const MaxRollHistory = 500

func initializeSessionDiceState(session *Session) bool {
	changed := false
	if session.RollHistory == nil {
		session.RollHistory = []dice.RollEvent{}
		changed = true
	}
	if len(session.RollHistory) > MaxRollHistory {
		session.RollHistory = append([]dice.RollEvent(nil), session.RollHistory[len(session.RollHistory)-MaxRollHistory:]...)
		changed = true
	}
	return changed
}

func validateSessionDiceState(session *Session) error {
	if session == nil {
		return errors.New("session is nil")
	}
	if len(session.RollHistory) > MaxRollHistory {
		return fmt.Errorf("roll history exceeds limit %d", MaxRollHistory)
	}
	if len(session.RollHistory) > 0 && session.RollRevision == 0 {
		return errors.New("roll revision must be positive when history is not empty")
	}
	eventIDs := make(map[string]struct{}, len(session.RollHistory))
	for index, event := range session.RollHistory {
		if err := validateRollEvent(event); err != nil {
			return fmt.Errorf("roll history event %d: %w", index, err)
		}
		if _, duplicate := eventIDs[event.ID]; duplicate {
			return fmt.Errorf("duplicate roll event id %q", event.ID)
		}
		eventIDs[event.ID] = struct{}{}
	}
	for stream, receipt := range session.Receipts {
		if receipt.RollEvent == nil {
			continue
		}
		if receipt.Error != "" {
			return fmt.Errorf("receipt %q has both roll event and error", stream)
		}
		if err := validateRollEvent(*receipt.RollEvent); err != nil {
			return fmt.Errorf("receipt %q roll event: %w", stream, err)
		}
	}
	return validateActionJournal(session)
}

func validateRollEvent(event dice.RollEvent) error {
	if event.ID == "" || event.SceneID == "" || event.UserID == "" || event.AuthorName == "" || event.Timestamp.IsZero() {
		return errors.New("roll event is missing server metadata")
	}
	groups := event.Groups
	if len(groups) == 0 {
		if err := dice.ValidateParameters(event.Count, event.Sides); err != nil {
			return err
		}
		groups = []dice.DiceGroup{{Count: event.Count, Sides: event.Sides, Results: event.Results}}
	} else if event.Count != 0 || event.Sides != 0 {
		return errors.New("grouped roll contains legacy dice fields")
	}
	if err := dice.ValidateGroups(groups); err != nil {
		return err
	}
	diceTotal := 0
	flattened := make([]int, 0, len(event.Results))
	for _, group := range groups {
		if len(group.Results) != group.Count {
			return errors.New("roll group result count does not match dice count")
		}
		for _, result := range group.Results {
			if result < 1 || result > group.Sides {
				return fmt.Errorf("roll result %d is outside [1,%d]", result, group.Sides)
			}
			flattened = append(flattened, result)
			diceTotal += result
		}
	}
	if !slices.Equal(flattened, event.Results) {
		return errors.New("roll results do not match grouped results")
	}
	if err := dice.ValidateRollNumber("modifier", event.Modifier); err != nil {
		return err
	}
	if err := dice.ValidateRollNumber("total", event.Total); err != nil {
		return err
	}
	if event.Total != float64(diceTotal)+event.Modifier {
		return errors.New("roll total does not match results and modifier")
	}
	if event.CharacterInstanceID == "" && event.CharacterName != "" {
		return errors.New("roll character metadata is incomplete")
	}
	return nil
}

func cloneRollEvent(event dice.RollEvent) dice.RollEvent {
	event.Results = append([]int(nil), event.Results...)
	event.Groups = append([]dice.DiceGroup(nil), event.Groups...)
	for index := range event.Groups {
		event.Groups[index].Results = append([]int(nil), event.Groups[index].Results...)
	}
	return event
}

func appendRollHistory(session *Session, event dice.RollEvent) {
	if len(session.RollHistory) >= MaxRollHistory {
		kept := make([]dice.RollEvent, 0, MaxRollHistory)
		kept = append(kept, session.RollHistory[len(session.RollHistory)-MaxRollHistory+1:]...)
		session.RollHistory = kept
	}
	session.RollHistory = append(session.RollHistory, cloneRollEvent(event))
}

func (s *Server) diceCommand(session *Session, peer *peer, command Command) (committed *ChangeSet) {
	if command.at.IsZero() {
		command.at = time.Now()
	}
	if session.Receipts == nil {
		session.Receipts = map[string]Receipt{}
	}
	stream := peer.member.ID + ":" + command.Client
	previousReceipt := session.Receipts[stream]
	var payload any = command
	if command.Type == "actionExecute" {
		payload = actionCommandWire{BattleContext: command.BattleContext, Type: command.Type, Client: command.Client, Seq: command.Seq, SceneID: command.SceneID, Action: command.Action, ActionStep: command.ActionStep, ActionGeneration: command.ActionGeneration, PreviewRevision: command.PreviewRevision}
	}
	encoded, _ := json.Marshal(payload)
	sum := sha256.Sum256(encoded)
	digest := hex.EncodeToString(sum[:])
	if command.invalidActionDigest != "" {
		digest = command.invalidActionDigest
	}
	ack := func(receipt Receipt, replayed bool) {
		response := map[string]any{
			"type": "ack", "client": command.Client, "seq": command.Seq, "error": receipt.Error,
			"sceneId": command.SceneID, "rollRevision": session.RollRevision,
		}
		if receipt.RollEvent != nil {
			response["sceneId"] = receipt.RollEvent.SceneID
			response["rollEvent"] = cloneRollEvent(*receipt.RollEvent)
			response["replayed"] = true
		}
		if command.Type == "actionExecute" {
			response["actionGeneration"] = session.ActionGeneration
			if step := command.ActionStep; step != nil {
				var progress *actionProgressView
				if current := session.PendingActions[step.ExecutionID]; current != nil {
					progress = projectActionProgress(session, audienceForAction(session, peer), current)
				}
				response["actionProgress"] = progress
			}
			if receipt.Error != "" && !receipt.RequirementFailed && peerUsesPlayerProjection(peer) {
				switch receipt.Error {
				case "target: " + errActionTargetRejected.Error(), errActionTargetRejected.Error():
					response["error"] = errActionTargetRejected.Error()
				case "context: " + targetOutsideVision:
					response["error"] = targetOutsideVision
				case previewContextChangedIssue, errActionOutOfRange.Error(), errRuleMovement.Error(), "Цель недоступна, вне дальности или масштаб не задан", "Токен исполнителя недоступен", "Выберите токен исполнителя на текущем этаже", "Токен цели недоступен", "Точка недоступна", "Действие или источник недоступны":
					response["error"] = receipt.Error
				default:
					if !slices.ContainsFunc(publicBudgetErrors[:], func(reason error) bool { return receipt.Error == reason.Error() }) && !isPublicProgressError(receipt.Error) {
						response["error"] = "action rejected"
					}
				}
			}
			if recording := peer.npcRecording; recording != nil && receipt.Error != "" && !replayed {
				recording.rejectedAction(response["error"].(string))
			}
		}
		if receipt.Action != nil {
			response["replayed"] = replayed
			response["actionRevision"] = session.ActionRevision
			response["characterRevision"] = session.CharacterRevision
			a := audienceForAction(session, peer)
			e := receipt.Action
			if public, ok := a.project(e); ok {
				response["action"] = public
				if e.ObjectResponse != nil && e.UserID == peer.member.ID {
					name := "Объект"
					if e.Target != nil {
						if scene := session.Scenes[e.SceneID]; scene != nil {
							if element := scene.Elements[e.Target.ElementID]; element.Name != "" {
								name = element.Name
							}
						}
					}
					reaction := map[string]any{"type": "objectReaction", "sceneId": e.SceneID, "executionId": e.ExecutionID, "text": e.ObjectResponse.Text, "name": name}
					if e.ObjectResponse.ImageAssetID != "" {
						if media := objectMediaPayload(session, peer.member, e.ObjectResponse.ImageAssetID); media != nil {
							reaction["media"] = media
						}
					}
					response["objectReaction"] = reaction
				}
				if (!e.SpatialArea || peerCanReadTrace(peer)) && a.seesCharacter(e.CharacterID, true) && (e.Target == nil || e.Target.ElementID != "" && a.seesHistoricalTarget(*e.Target) || a.seesCharacter(e.Target.CharacterID, true)) {
					response["details"] = e.Details
				}
			}
		}
		s.send(peer, response)
	}
	if command.Seq == 0 || command.Client == "" || len(command.Client) > 80 {
		s.send(peer, map[string]string{"type": "fatal", "message": "Некорректный поток команд"})
		return
	}
	minGeneration, knownStream := session.ActionStreams[stream]
	if !knownStream {
		minGeneration = session.ActionGeneration
	}
	expired := command.Type == "actionExecute" && (command.ActionGeneration < minGeneration || command.ActionGeneration > session.ActionGeneration)
	if command.Seq == previousReceipt.Seq && !expired {
		if previousReceipt.Digest != digest {
			s.send(peer, map[string]string{"type": "fatal", "message": "Номер команды уже занят другой командой. Откройте стол в новой вкладке"})
			return
		}
		ack(previousReceipt, true)
		return
	}
	if command.Type == "actionExecute" && (expired || command.Seq < previousReceipt.Seq) {
		for i := len(session.ActionHistory) - 1; i >= 0; i-- {
			e := &session.ActionHistory[i]
			if e.Stream == stream && e.Seq == command.Seq && e.Digest == digest {
				ack(Receipt{Action: e}, true)
				return
			}
		}
	}
	if expired {
		s.send(peer, map[string]any{"type": "fatal", "message": "Поколение потока команд устарело. Откройте новую вкладку", "actionGeneration": session.ActionGeneration})
		return
	}
	if command.Seq < previousReceipt.Seq || command.Seq != previousReceipt.Seq+1 {
		s.send(peer, map[string]string{"type": "fatal", "message": "Нарушена последовательность команд. Откройте новую вкладку"})
		return
	}

	// An asynchronous rotation still owns its sequence until its receipt is
	// committed. It must not be able to overwrite an action's newer receipt.
	if command.Type == "actionExecute" {
		for _, pending := range s.rotationJobs {
			if pending.sessionID == session.ID && pending.memberID == peer.member.ID && pending.client == command.Client {
				s.send(peer, map[string]any{"type": "fatal", "message": "Поток занят незавершённой командой"})
				return
			}
		}
	}
	var actionRequest *ActionExecutionRequest
	var selectedTarget string
	timeIssue := session.playerTimeIssue(peer, command)
	if timeIssue == "" && command.Type == "actionExecute" && session.combatIssue(command) == "" && command.invalidActionDigest == "" && (command.Action == nil) != (command.ActionStep == nil) &&
		previewContextMatches(peer, command) && command.SceneID == peer.sceneID {
		actionRequest = command.Action
		if step := command.ActionStep; step != nil && !step.Cancel {
			if progress := session.PendingActions[step.ExecutionID]; progress != nil && progress.SceneID == peer.sceneID {
				active := activeActionProgress(progress)
				valid := active.Decision == nil && progress.OwnerID == peer.member.ID && progress.Version == step.Version && active.StepID == step.StepID
				if !valid {
					a := audienceForActionAt(session, peer, command.at)
					valid = a.validChoiceAnswer(progress, active, step) || a.validCheckAnswer(progress, step)
				}
				if valid {
					actionRequest = &active.Request
					if step.Target != nil && audienceForActionAt(session, peer, command.at).seesActionTarget(*step.Target) {
						selectedTarget = step.Target.CharacterID
					} else if active.Help != nil && active.Help.Final && step.ChoiceID == "accept" {
						if o, ok := active.Help.replySelection(step); ok {
							t := session.Scenes[peer.sceneID].Tokens[step.TargetTokenID]
							if t.CharacterInstanceID == o.Targets[0].Character && audienceForActionAt(session, peer, command.at).seesTargetToken(t) {
								selectedTarget = t.CharacterInstanceID
							}
						}
					}
				}
			} else if step.StepID == "turn-prompt" {
				actionRequest = turnActionRequest(session, peer, command)
			}
		}
		if actionRequest != nil && peer.playerPreview && !audienceForActionAt(session, peer, command.at).controlsActionActor(*actionRequest) {
			actionRequest = nil
		}
		if actionRequest != nil && (command.ActionStep != nil || len(session.Ruleset.actionPlans[actionRequest.ActionID].steps) != 0) {
			s.expireSessionActions(session, time.Now())
		}
	}
	if actionRequest != nil && session.areaModifiersDirty {
		if err := s.flushAreaMembership(session, command.at); err != nil {
			s.send(peer, map[string]any{"type": "saveError", "client": command.Client, "seq": command.Seq, "message": "Не удалось обновить эффекты области"})
			return
		}
	}
	// Resolve deadlines on the actor and target before reading their stats.
	// Replays above return the stored receipt without re-entering this path.
	if actionRequest != nil && len(session.realRecipients()) > 0 {
		now := command.at
		b := effectClockBatch{ss: session}
		req := actionRequest
		ids := []string{req.CharacterID}
		if req.Target != nil && req.Target.CharacterID != req.CharacterID {
			ids = append(ids, req.Target.CharacterID)
		}
		if selectedTarget != "" && !slices.Contains(ids, selectedTarget) {
			ids = append(ids, selectedTarget)
		}
		for _, id := range ids {
			if session.realRecipients()[id] {
				if err := b.advance(id, now, session.realInterval(), false, false, false); err != nil {
					b.rollback()
					s.send(peer, map[string]any{"type": "saveError", "client": command.Client, "seq": command.Seq, "message": "Не удалось обработать время персонажа"})
					return
				}
			}
		}
		if len(b.changed) > 0 {
			if err := s.commitClockBatches(now, []*effectClockBatch{&b}); err != nil || b.backlog {
				s.send(peer, map[string]any{"type": "saveError", "client": command.Client, "seq": command.Seq, "message": "Изменения времени ещё не подтверждены, повторите действие"})
				return
			}
		}
	}
	oldDirty := s.dirty
	before := currentChangeRevisions(session, peer.sceneID)
	oldRevision := session.RollRevision
	oldHistory := session.RollHistory
	var event *dice.RollEvent
	var action *actionCommit
	issue := ""
	var requirement *unmetRequirement
	sceneID := peer.sceneID
	if timeIssue != "" {
		issue = timeIssue
	} else if sceneID == "" || command.SceneID != "" && command.SceneID != sceneID {
		issue = "Бросок требует подписки на указанную сцену"
	} else if why := session.combatIssue(command); command.Type == "actionExecute" && why != "" {
		issue = why
	} else if command.Type == "actionExecute" {
		var err error
		action, err = s.prepareAction(session, peer, command, stream, digest)
		if err != nil {
			if errors.As(err, &requirement) {
				issue = requirement.Error()
			} else {
				issue = err.Error()
			}
		} else {
			action.apply(session)
			if err = action.resolveAutomaticDefense(session, s); err == nil {
				err = action.reconcileAreas(session)
			}
			if err == nil {
				err = action.finishTurnAction(session, command)
			}
			if err != nil {
				action.rollback(session)
				session.RollRevision = oldRevision
				action = nil
				issue = err.Error()
			}
		}
	} else if command.Roll == nil {
		issue = "Параметры броска не заданы"
	} else if !previewContextMatches(peer, command) {
		issue = previewContextChangedIssue
	} else if peer.playerPreview && command.Roll.CharacterInstanceID != "" && !audienceForAction(session, peer).seesCharacter(command.Roll.CharacterInstanceID, true) {
		issue = "Персонаж недоступен в режиме игрока"
	} else {
		rolled, err := s.rollService.Execute(session, sceneID, peer.member, *command.Roll)
		if err != nil {
			issue = err.Error()
		} else {
			rolled = cloneRollEvent(rolled)
			event = &rolled
			session.RollRevision++
			appendRollHistory(session, rolled)
		}
	}

	receipt := Receipt{Seq: command.Seq, Error: issue, RequirementFailed: requirement != nil, Digest: digest, Updated: time.Now().Unix()}
	if event != nil {
		copy := cloneRollEvent(*event)
		receipt.RollEvent = &copy
	}
	if action != nil && action.deferred == nil {
		receipt.Action = &action.entry
	}
	newActionStream := command.Type == "actionExecute" && !knownStream
	if newActionStream {
		if session.ActionStreams == nil {
			session.ActionStreams = make(map[string]uint64)
		}
		session.ActionStreams[stream] = session.ActionGeneration
	}
	session.Receipts[stream] = receipt
	s.dirty = true
	changes := newChangeBuilder(session, sceneID, peer.member.ID, command, stream, digest, before)
	if action != nil {
		changes.game = true
		changes.action(session, action)
	} else if event != nil && len(oldHistory) == MaxRollHistory {
		changes.evictedRoll = oldHistory[0].ID
	}
	if err := changes.save(s, session); err != nil {
		if action != nil {
			action.rollback(session)
		}
		if newActionStream {
			delete(session.ActionStreams, stream)
		}
		session.RollRevision = oldRevision
		session.RollHistory = oldHistory
		if previousReceipt.Seq == 0 {
			delete(session.Receipts, stream)
		} else {
			session.Receipts[stream] = previousReceipt
		}
		s.dirty = oldDirty
		if errors.Is(err, errCombatCapacity) {
			s.rejectEdit(session, peer, command, stream, digest, previousReceipt, errCombatCapacity)
			return
		}
		s.send(peer, map[string]any{"type": "saveError", "client": command.Client, "seq": command.Seq, "message": "Не удалось сохранить команду. Можно повторить отправку"})
		return
	}
	if s.pruneStoredReceipts(session, stream) {
		s.dirty = true
	}
	if event != nil {
		s.publishRoll(session, *event)
	}
	if action != nil {
		if action.movement != nil {
			action.movement.publish(s, session)
		}
		// Only newly committed commands reach this point. A rejected action,
		// rollback or receipt replay must never start another panic.
		for _, earlier := range action.earlier {
			s.publishNPCThreats(session, session.Scenes[sceneID], earlier, command.at)
		}
		s.publishNPCThreats(session, session.Scenes[sceneID], action, command.at)
		if len(action.earlier) == 0 && action.areaClock == nil {
			s.publishAction(session, action)
		} else {
			for _, commit := range compoundPublication(action) {
				s.publishAction(session, commit)
			}
		}
	}
	ack(session.Receipts[stream], false)
	return &changes.set
}

func (s *Server) publishRoll(session *Session, event dice.RollEvent) {
	scene := session.Scenes[event.SceneID]
	if scene == nil {
		return
	}
	for peer := range s.peers {
		if peer.session != session.ID || peer.sceneID != event.SceneID || !sceneVisible(scene, peer.member) {
			continue
		}
		if !rollVisibleInVision(session, peer, event) {
			continue
		}
		s.send(peer, map[string]any{
			"type": "rollEvent", "sceneId": event.SceneID, "rollRevision": session.RollRevision,
			"replayed": false, "event": cloneRollEvent(event),
		})
	}
}

func rollVisibleInVision(ss *Session, p *peer, event dice.RollEvent) bool {
	scene := ss.Scenes[p.sceneID]
	if event.CharacterInstanceID == "" || scene == nil || !scene.ObstacleSettings.FieldOfView || !peerUsesPlayerProjection(p) {
		return true
	}
	return audienceForAction(ss, p).seesCharacter(event.CharacterInstanceID, event.UserID == p.member.ID)
}

func rollHistoryForScene(session *Session, sceneID string) []dice.RollEvent {
	events := make([]dice.RollEvent, 0)
	for _, event := range session.RollHistory {
		if event.SceneID == sceneID {
			events = append(events, cloneRollEvent(event))
		}
	}
	return events
}

func (s *Server) sendRollHistory(session *Session, peer *peer) {
	scene := session.Scenes[peer.sceneID]
	if !sceneVisible(scene, peer.member) {
		return
	}
	actions, hasMore := actionHistoryPageForPeer(session, peer, 0)
	rolls := rollHistoryForScene(session, scene.ID)
	if scene.ObstacleSettings.FieldOfView && peerUsesPlayerProjection(peer) {
		rolls = slices.DeleteFunc(rolls, func(event dice.RollEvent) bool { return !rollVisibleInVision(session, peer, event) })
	}
	s.send(peer, map[string]any{
		"type": "rollHistory", "sceneId": scene.ID, "rollRevision": session.RollRevision,
		"replayed": true, "events": rolls,
		"actionRevision": session.ActionRevision, "actionGeneration": session.ActionGeneration,
		"actions": actions, "actionHistoryHasMore": hasMore,
		"pendingActions": pendingActionViews(session, peer),
	})
}

func (s *Server) sendActionTraceHistory(session *Session, peer *peer) {
	if !peerCanReadTrace(peer) || !sceneVisible(session.Scenes[peer.sceneID], peer.member) {
		return
	}
	actions, hasMore := actionHistoryPageForPeer(session, peer, 0)
	s.send(peer, map[string]any{"type": "actionTraceHistory", "sceneId": peer.sceneID, "actions": actions, "actionHistoryHasMore": hasMore})
}

// Older action history is requested only when the user scrolls the GM debug
// journal. The cursor is an exclusive revision, never a client-visible offset.
func (s *Server) sendActionHistoryPage(session *Session, peer *peer, beforeRevision uint64) {
	if beforeRevision == 0 || !peerCanReadTrace(peer) || !sceneVisible(session.Scenes[peer.sceneID], peer.member) {
		return
	}
	actions, hasMore := actionHistoryPageForPeer(session, peer, beforeRevision)
	s.send(peer, map[string]any{
		"type": "actionHistoryPage", "sceneId": peer.sceneID,
		"beforeActionRevision": beforeRevision, "actions": actions,
		"actionHistoryHasMore": hasMore,
	})
}
