package catalog

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
)

var hermesReady = regexp.MustCompile(`HERMES_BACKEND_READY port=(\d+)`)

type hermesProfiles struct {
	Profiles []struct {
		Name     string `json:"name"`
		Model    string `json:"model"`
		Provider string `json:"provider"`
	} `json:"profiles"`
}

type hermesOptions struct {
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
func (o hermesOptions) models() []Model {
	var models []Model
	for _, row := range o.Rows {
		for _, id := range row.Models {
			models = append(models, Model{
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

// readHermes reads the model options for the active profile, then per profile.
func readHermes(ctx context.Context, command, dir string) (Catalog, error) {
	token := secret()
	proc, err := start(command, dir, true, "HERMES_DASHBOARD_SESSION_TOKEN="+token)
	if err != nil {
		return Catalog{}, err
	}
	defer proc.stop()
	port, err := serverAddress(ctx, proc, hermesReady)
	if err != nil {
		return Catalog{}, err
	}
	base := "http://127.0.0.1:" + port
	auth := func(request *http.Request) { request.Header.Set("X-Hermes-Session-Token", token) }
	var listed hermesProfiles
	if err := getJSON(ctx, base+"/api/profiles", auth, &listed); err != nil {
		return Catalog{}, err
	}
	// Hermes narrows the profile list when an isolated backend starts in a named
	// profile. The default profile can list every profile, but the original
	// backend must still answer model queries in the user's launch context.
	if len(listed.Profiles) == 1 && listed.Profiles[0].Name != "default" {
		listed, err = readHermesDefaultProfiles(ctx, command, dir, token, auth)
		if err != nil {
			return Catalog{}, fmt.Errorf("list Hermes profiles from default probe: %w", err)
		}
	}
	var active hermesOptions
	if err := getJSON(ctx, base+"/api/model/options", auth, &active); err != nil {
		return Catalog{}, err
	}
	cat := Catalog{Models: active.models()}
	for _, profile := range listed.Profiles {
		var scoped hermesOptions
		if err := getJSON(ctx, base+"/api/model/options?profile="+url.QueryEscape(profile.Name), auth, &scoped); err != nil {
			return Catalog{}, err
		}
		detail := strings.Join(nonEmpty(profile.Model, profile.Provider), " · ")
		cat.Profiles = append(cat.Profiles, Profile{Name: profile.Name, Detail: detail, Models: scoped.models()})
	}
	return cat, nil
}

func readHermesDefaultProfiles(ctx context.Context, command, dir, token string, auth func(*http.Request)) (hermesProfiles, error) {
	fields := strings.Fields(command)
	args := append([]string{"-p", "default"}, fields[1:]...)
	var listed hermesProfiles
	proc, err := startArgs(fields[0], args, dir, true, "HERMES_DASHBOARD_SESSION_TOKEN="+token)
	if err != nil {
		return listed, err
	}
	defer proc.stop()
	port, err := serverAddress(ctx, proc, hermesReady)
	if err != nil {
		return listed, err
	}
	err = getJSON(ctx, "http://127.0.0.1:"+port+"/api/profiles", auth, &listed)
	return listed, err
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
