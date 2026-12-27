package muse

import (
	"context"
	"encoding/json"

	"github.com/YoanWai/agent-manager/internal/catalog"
)

func readModels(ctx context.Context, command, dir string, vars map[string]string) (catalog.Catalog, error) {
	proc, err := catalog.Start(command, dir, false, vars)
	if err != nil {
		return catalog.Catalog{}, err
	}
	defer proc.Stop()
	client := &catalog.RPC{Process: proc}
	if err := client.Initialize(ctx); err != nil {
		return catalog.Catalog{}, err
	}
	var listed struct {
		Models []struct {
			ModelID      string          `json:"modelId"`
			DisplayLabel string          `json:"displayLabel"`
			IsDefault    bool            `json:"isDefault"`
			Variants     json.RawMessage `json:"variants"`
		} `json:"models"`
	}
	if err := client.Call(ctx, "model/list", map[string]any{}, &listed); err != nil {
		return catalog.Catalog{}, err
	}
	var cat catalog.Catalog
	for _, model := range listed.Models {
		entry := catalog.Model{ID: model.ModelID, Label: model.DisplayLabel, Default: model.IsDefault}
		// A known set is an array; the only other shape is "unknown".
		if len(model.Variants) > 0 && model.Variants[0] == '[' {
			if err := json.Unmarshal(model.Variants, &entry.Efforts); err != nil {
				return catalog.Catalog{}, err
			}
		}
		cat.Models = append(cat.Models, entry)
	}
	return cat, nil
}
