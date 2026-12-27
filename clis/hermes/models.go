package hermes

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"

	"github.com/YoanWai/agent-manager/internal/catalog"
)

var serverReady = regexp.MustCompile(`HERMES_BACKEND_READY port=(\d+)`)

type profileList struct {
	Profiles []struct {
		Name     string `json:"name"`
		Model    string `json:"model"`
		Provider string `json:"provider"`
	} `json:"profiles"`
}

type modelOptions struct {
	Model    string `json:"model"`
	Provider string `json:"provider"`
	Rows     []struct {
		Slug         string   `json:"slug"`
		Name         string   `json:"name"`
		Models       []string `json:"models"`
		Capabilities map[string]struct {
			Reasoning bool `json:"reasoning"`
		} `json:"capabilities"`
	} `json:"providers"`
}

// Hermes says whether a model reasons, not which levels, so those are typed.
func (o modelOptions) models() []catalog.Model {
	var models []catalog.Model
	for _, row := range o.Rows {
		for _, id := range row.Models {
			models = append(models, catalog.Model{
				ID:          id,
				Provider:    row.Slug,
				Label:       row.Name,
				EffortTyped: row.Capabilities[id].Reasoning,
				Default:     row.Slug == o.Provider && id == o.Model,
			})
		}
	}
	return models
}

// readModels reads the model options for the active profile, then per profile.
func readModels(ctx context.Context, command, dir string, vars map[string]string) (catalog.Catalog, error) {
	// The token keeps other local processes off the server.
	token := rand.Text()
	proc, err := catalog.Start(command, dir, true, vars, "HERMES_DASHBOARD_SESSION_TOKEN="+token)
	if err != nil {
		return catalog.Catalog{}, err
	}
	defer proc.Stop()
	port, err := serverPort(ctx, proc)
	if err != nil {
		return catalog.Catalog{}, err
	}
	base := "http://127.0.0.1:" + port
	auth := func(request *http.Request) { request.Header.Set("X-Hermes-Session-Token", token) }
	var listed profileList
	if err := getJSON(ctx, base+"/api/profiles", auth, &listed); err != nil {
		return catalog.Catalog{}, err
	}
	// Hermes narrows the profile list when an isolated backend starts in a named
	// profile. The default profile can list every profile, but the original
	// backend must still answer model queries in the user's launch context.
	if len(listed.Profiles) == 1 && listed.Profiles[0].Name != "default" {
		listed, err = readDefaultProfiles(ctx, command, dir, vars, token, auth)
		if err != nil {
			return catalog.Catalog{}, fmt.Errorf("list Hermes profiles from default probe: %w", err)
		}
	}
	var active modelOptions
	if err := getJSON(ctx, base+"/api/model/options", auth, &active); err != nil {
		return catalog.Catalog{}, err
	}
	cat := catalog.Catalog{Models: active.models()}
	for _, profile := range listed.Profiles {
		var scoped modelOptions
		if err := getJSON(ctx, base+"/api/model/options?profile="+url.QueryEscape(profile.Name), auth, &scoped); err != nil {
			return catalog.Catalog{}, err
		}
		detail := strings.Join(nonEmpty(profile.Model, profile.Provider), " · ")
		cat.Profiles = append(cat.Profiles, catalog.Profile{Name: profile.Name, Detail: detail, Models: scoped.models()})
	}
	return cat, nil
}

func readDefaultProfiles(ctx context.Context, command, dir string, vars map[string]string, token string, auth func(*http.Request)) (profileList, error) {
	fields := strings.Fields(command)
	args := append([]string{"-p", "default"}, fields[1:]...)
	var listed profileList
	proc, err := catalog.StartArgs(fields[0], args, dir, true, vars, "HERMES_DASHBOARD_SESSION_TOKEN="+token)
	if err != nil {
		return listed, err
	}
	defer proc.Stop()
	port, err := serverPort(ctx, proc)
	if err != nil {
		return listed, err
	}
	err = getJSON(ctx, "http://127.0.0.1:"+port+"/api/profiles", auth, &listed)
	return listed, err
}

// serverPort reads the server's output up to the line that names its port.
func serverPort(ctx context.Context, proc *catalog.Process) (string, error) {
	for {
		line, err := proc.Next(ctx)
		if err != nil {
			return "", err
		}
		if match := serverReady.FindSubmatch(line); match != nil {
			return string(match[1]), nil
		}
	}
}

func getJSON(ctx context.Context, url string, auth func(*http.Request), out any) error {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	auth(request)
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(response.Body, 512))
		return fmt.Errorf("GET %s: %s %s", request.URL.Path, response.Status, body)
	}
	return json.NewDecoder(response.Body).Decode(out)
}

func nonEmpty(values ...string) []string {
	var kept []string
	for _, value := range values {
		if value != "" {
			kept = append(kept, value)
		}
	}
	return kept
}
