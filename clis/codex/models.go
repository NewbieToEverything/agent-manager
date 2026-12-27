package codex

import (
	"context"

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
	var cat catalog.Catalog
	params := map[string]any{}
	for {
		var page struct {
			Data []struct {
				Model                     string `json:"model"`
				DisplayName               string `json:"displayName"`
				Hidden                    bool   `json:"hidden"`
				IsDefault                 bool   `json:"isDefault"`
				DefaultReasoningEffort    string `json:"defaultReasoningEffort"`
				SupportedReasoningEfforts []struct {
					ReasoningEffort string `json:"reasoningEffort"`
				} `json:"supportedReasoningEfforts"`
			} `json:"data"`
			NextCursor *string `json:"nextCursor"`
		}
		if err := client.Call(ctx, "model/list", params, &page); err != nil {
			return catalog.Catalog{}, err
		}
		for _, model := range page.Data {
			if model.Hidden {
				continue
			}
			entry := catalog.Model{ID: model.Model, Label: model.DisplayName, DefaultEffort: model.DefaultReasoningEffort, Default: model.IsDefault}
			for _, effort := range model.SupportedReasoningEfforts {
				entry.Efforts = append(entry.Efforts, effort.ReasoningEffort)
			}
			cat.Models = append(cat.Models, entry)
		}
		if page.NextCursor == nil {
			return cat, nil
		}
		params = map[string]any{"cursor": *page.NextCursor}
	}
}
