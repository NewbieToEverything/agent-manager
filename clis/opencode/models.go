package opencode

import (
	"context"
	"maps"
	"os"
	"regexp"
	"strings"

	"github.com/YoanWai/agent-manager/internal/catalog"
	"github.com/YoanWai/agent-manager/internal/tmux"
)

// modelRow is one row of `opencode models`: provider/model, the form its
// launch takes. A model id can hold slashes of its own.
var modelRow = regexp.MustCompile(`^[^\s/]+/\S+$`)

// opencode's server answers the list before its plugins have settled on a
// cold start, and says so; the next ask lands after they have.
const settling = "did not finish activating"

const asks = 3

// `opencode models` names no default and no labels, so the picker shows ids.
func readModels(ctx context.Context, command, dir string, vars map[string]string) (catalog.Catalog, error) {
	vars = forNextSession(vars)
	for ask := 1; ; ask++ {
		cat, err := askModels(ctx, command, dir, vars)
		if err == nil || ask == asks || !strings.Contains(err.Error(), settling) {
			return cat, err
		}
	}
}

// forNextSession hides the config of the session this process runs in, if
// any, since the session the list is for launches without it.
func forNextSession(vars map[string]string) map[string]string {
	next := map[string]string{}
	for _, name := range []string{configFileVar, configContentVar} {
		if os.Getenv(name) != "" {
			next[name] = tmux.UserEnv(name)
		}
	}
	maps.Copy(next, vars)
	return next
}

func askModels(ctx context.Context, command, dir string, vars map[string]string) (catalog.Catalog, error) {
	ids, err := catalog.PrintedRows(ctx, command, dir, vars, modelRow)
	if err != nil {
		return catalog.Catalog{}, err
	}
	var cat catalog.Catalog
	for _, id := range ids {
		cat.Models = append(cat.Models, catalog.Model{ID: id})
	}
	return cat, nil
}
