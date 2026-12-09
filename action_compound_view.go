package main

import (
	"fmt"
	"slices"
	"time"
)

type actionCallSourceView struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type actionCallCandidateView struct {
	ID       string                 `json:"id"`
	Name     string                 `json:"name"`
	Selector string                 `json:"selector,omitempty"`
	Policy   map[string]any         `json:"policy,omitempty"`
	Spatial  bool                   `json:"spatial,omitempty"`
	Sources  []actionCallSourceView `json:"sources,omitempty"`
}

type actionCallView struct {
	Done       int                       `json:"done"`
	Count      int                       `json:"count"`
	Optional   bool                      `json:"optional,omitempty"`
	Candidates []actionCallCandidateView `json:"candidates,omitempty"`
}

func projectActionCall(session *Session, current *actionProgress, call *actionCall, canChoose bool) *actionCallView {
	view := &actionCallView{Done: current.Call.Done, Count: current.Call.Count, Optional: call.optional}
	if !canChoose {
		return view
	}
	reg, err := rollRegistry(session)
	if err != nil {
		return view
	}
	actor := effectiveCharacterConfig(session.CharacterInstances[current.Request.CharacterID], reg)
	var granted []ActionSource
	if slices.ContainsFunc(call.candidates, func(candidate actionCallCandidate) bool {
		return !session.Ruleset.actionPlans[candidate.actionID].callOnly
	}) {
		state, err := characterStatsForRegistry(actor, reg)
		if err != nil {
			return view
		}
		granted = state.ActionSources
	}
	for _, candidate := range call.candidates {
		child := session.Ruleset.actionPlans[candidate.actionID]
		allowed := func(sourceID string) bool {
			return child.callOnly || slices.Contains(granted, ActionSource{ActionID: candidate.actionID, SourceID: sourceID})
		}
		option := actionCallCandidateView{ID: candidate.id, Name: candidate.name}
		if option.Name == "" {
			option.Name = reg.Actions[candidate.actionID].Name
		}
		if option.Name == "" {
			option.Name = "Поддействие"
		}
		if call.target == "choose" {
			option.Selector = child.selector
			option.Spatial = child.spatialIn(session.Scenes[current.SceneID])
			if option.Spatial {
				p := child.spatialPolicy
				option.Policy = map[string]any{"spatial": !p.disabled, "spatial_category": p.category, "ignore_spatial": p.ignore, "ignore_obstacle_presets": p.ignorePresets, "ignore_area_categories": p.ignoreAreas}
			}
		}
		switch call.source {
		case "choose":
			for _, item := range actor.Inventory {
				if item.Equipped && slices.Contains(candidate.objects, item.ObjectID) && allowed(item.ID) {
					option.Sources = append(option.Sources, actionCallSourceView{ID: item.ID, Name: inventoryItemName(reg.Objects, item)})
					if len(option.Sources) == maxCallSources {
						break
					}
				}
			}
			if len(option.Sources) == 0 {
				continue
			}
		case "same":
			if !allowed(current.Request.SourceID) || !allowedCallItem(session, actor.ID, current.Request.SourceID, candidate.objects) {
				continue
			}
		default:
			if !allowed("") {
				continue
			}
		}
		view.Candidates = append(view.Candidates, option)
	}
	return view
}

func compoundContextInvalid(session *Session, current *actionProgress, now time.Time) string {
	for frame := current; frame != nil; {
		if reason := actionProgressInvalid(session, frame, now); reason != "" {
			return reason
		}
		if frame.Call == nil {
			break
		}
		frame = frame.Call.Child
	}
	return ""
}

func validateActionCallState(root, frame *actionProgress, depth int) error {
	if depth > maxActionCallDepth || frame.CampaignID != root.CampaignID || frame.SceneID != root.SceneID ||
		frame.OwnerID != root.OwnerID || frame.Request.CharacterID != root.Request.CharacterID ||
		frame.Definition != root.Definition || frame.InCombat != root.InCombat || frame.TurnID != root.TurnID ||
		frame.ID == "" || frame.Status != "waiting" || frame.Step < 0 || frame.Step >= maxActionSteps ||
		frame.StepID == "" || frame.Version == 0 || frame.Version > maxCompoundOps+maxActionCalls+2 ||
		len(frame.Results) > maxActionSteps || len(frame.Rolls) > maxActionSteps || len(frame.Payment) > maxCostResources || !validActionOutcomes(frame.Outcomes) || !validSavedSpatialEffects(frame.SpatialEffects) {
		return fmt.Errorf("invalid saved subaction")
	}
	for _, result := range frame.Results {
		if _, ok := result.binding(); !ok {
			return fmt.Errorf("invalid saved subaction result")
		}
	}
	if call := frame.Call; call != nil {
		if call.Count < 1 || call.Count > maxActionCallRepeat || call.Done < 0 || call.Done >= call.Count {
			return fmt.Errorf("invalid saved repetition")
		}
		if _, ok := (actionStepValue{Type: exprNumber, Text: call.Sum}).binding(); !ok {
			return fmt.Errorf("invalid saved aggregate")
		}
		if call.Child != nil {
			if call.Child.ID == frame.ID || call.Candidate == "" {
				return fmt.Errorf("invalid saved child identity")
			}
			return validateActionCallState(root, call.Child, depth+1)
		}
	}
	return nil
}
