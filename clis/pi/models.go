package pi

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"

	"github.com/YoanWai/agent-manager/internal/catalog"
)

type listedModel struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Provider string `json:"provider"`
}

type rpcClient struct {
	proc   *catalog.Process
	lastID int
}

func (c *rpcClient) call(ctx context.Context, command map[string]any, out any) error {
	c.lastID++
	id := strconv.Itoa(c.lastID)
	command["id"] = id
	line, err := json.Marshal(command)
	if err != nil {
		return err
	}
	if err := c.proc.Send(line); err != nil {
		return err
	}
	for {
		line, err := c.proc.Next(ctx)
		if err != nil {
			return err
		}
		var response struct {
			ID      string          `json:"id"`
			Type    string          `json:"type"`
			Success bool            `json:"success"`
			Error   string          `json:"error"`
			Data    json.RawMessage `json:"data"`
		}
		if json.Unmarshal(line, &response) != nil || response.Type != "response" || response.ID != id {
			continue
		}
		if !response.Success {
			return errors.New(response.Error)
		}
		return json.Unmarshal(response.Data, out)
	}
}

// ReadModels sets each model in turn to read its thinking levels.
func ReadModels(ctx context.Context, command, dir string, vars map[string]string) (catalog.Catalog, error) {
	proc, err := catalog.Start(command, dir, false, vars)
	if err != nil {
		return catalog.Catalog{}, err
	}
	defer proc.Stop()
	client := &rpcClient{proc: proc}
	var available struct {
		Models []listedModel `json:"models"`
	}
	if err := client.call(ctx, map[string]any{"type": "get_available_models"}, &available); err != nil {
		return catalog.Catalog{}, err
	}
	var state struct {
		Model *listedModel `json:"model"`
	}
	if err := client.call(ctx, map[string]any{"type": "get_state"}, &state); err != nil {
		return catalog.Catalog{}, err
	}
	var cat catalog.Catalog
	for _, model := range available.Models {
		var set listedModel
		if err := client.call(ctx, map[string]any{"type": "set_model", "provider": model.Provider, "modelId": model.ID}, &set); err != nil {
			return catalog.Catalog{}, err
		}
		var thinking struct {
			Levels []string `json:"levels"`
		}
		if err := client.call(ctx, map[string]any{"type": "get_available_thinking_levels"}, &thinking); err != nil {
			return catalog.Catalog{}, err
		}
		cat.Models = append(cat.Models, catalog.Model{
			// pi's and omp's --model take provider/id as one pattern.
			ID:      model.Provider + "/" + model.ID,
			Label:   model.Name,
			Efforts: thinking.Levels,
			Default: state.Model != nil && state.Model.Provider == model.Provider && state.Model.ID == model.ID,
		})
	}
	return cat, nil
}
