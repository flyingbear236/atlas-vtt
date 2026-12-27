package server

import (
	"fmt"
	"slices"

	defs "planar/internal/definition"
	"planar/internal/rulesource"
)

type itemActionPresentation struct {
	Name        string `json:"name,omitempty"`
	Description string `json:"description,omitempty"`
}

func parseItemActionPresentation(raw any, grants []string, leaves map[string][]string) (map[string]itemActionPresentation, error) {
	if raw == nil {
		return nil, nil
	}
	fields, ok := raw.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("expected a table keyed by action reference")
	}
	result := make(map[string]itemActionPresentation, len(fields))
	for _, ref := range defs.SortedIDs(fields) {
		id, err := callReference(ref, "action")
		if err != nil {
			return nil, err
		}
		if !slices.Contains(grants, id) || len(leaves[id]) != 1 || leaves[id][0] != id {
			return nil, fmt.Errorf("%s must be a directly granted public action", ref)
		}
		if _, exists := result[id]; exists {
			return nil, fmt.Errorf("repeated presentation for %s", ref)
		}
		entry, ok := fields[ref].(map[string]any)
		if !ok {
			return nil, fmt.Errorf("%s must be a table", ref)
		}
		if err := defs.CheckStepFields(entry, "name description"); err != nil {
			return nil, fmt.Errorf("%s: %w", ref, err)
		}
		var presentation itemActionPresentation
		for _, field := range []struct {
			key string
			dst *string
			max int
		}{
			{"name", &presentation.Name, defs.MaxDefinitionNameRunes},
			{"description", &presentation.Description, defs.MaxDefinitionDescriptionRunes},
		} {
			value, err := rulesource.String(entry, field.key, false)
			if err == nil {
				err = defs.ValidateText(field.key, value, field.max, true)
			}
			if err != nil {
				return nil, fmt.Errorf("%s: %w", ref, err)
			}
			*field.dst = value
		}
		result[id] = presentation
	}
	return result, nil
}
