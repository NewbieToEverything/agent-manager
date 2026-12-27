package claude

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/YoanWai/agent-manager/internal/catalog"
)

// readModels reads the models off the Agent SDK's initialize response.
func readModels(ctx context.Context, command, dir string, vars map[string]string) (catalog.Catalog, error) {
	proc, err := catalog.Start(command, dir, false, vars)
	if err != nil {
		return catalog.Catalog{}, err
	}
	defer proc.Stop()
	const requestID = "catalog"
	request, err := json.Marshal(map[string]any{
		"type":       "control_request",
		"request_id": requestID,
		"request":    map[string]string{"subtype": "initialize"},
	})
	if err != nil {
		return catalog.Catalog{}, err
	}
	if err := proc.Send(request); err != nil {
		return catalog.Catalog{}, err
	}
	for {
		line, err := proc.Next(ctx)
		if err != nil {
			return catalog.Catalog{}, err
		}
		var message struct {
			Type     string `json:"type"`
			Response struct {
				Subtype   string `json:"subtype"`
				RequestID string `json:"request_id"`
				Error     string `json:"error"`
				Response  struct {
					Models []struct {
						Value                 string   `json:"value"`
						DisplayName           string   `json:"displayName"`
						SupportedEffortLevels []string `json:"supportedEffortLevels"`
					} `json:"models"`
				} `json:"response"`
			} `json:"response"`
		}
		if json.Unmarshal(line, &message) != nil || message.Type != "control_response" || message.Response.RequestID != requestID {
			continue
		}
		if message.Response.Subtype != "success" {
			return catalog.Catalog{}, errors.New(message.Response.Error)
		}
		var cat catalog.Catalog
		for _, model := range message.Response.Response.Models {
			cat.Models = append(cat.Models, catalog.Model{
				ID:      model.Value,
				Label:   model.DisplayName,
				Efforts: model.SupportedEffortLevels,
				// The SDK lists the model a session starts on as "default".
				Default: model.Value == "default",
			})
		}
		return cat, nil
	}
}
