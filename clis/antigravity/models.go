package antigravity

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"

	"github.com/YoanWai/agent-manager/internal/catalog"
)

// modelRow is one row of `agy models`: the id, a tab, the label.
var modelRow = regexp.MustCompile(`^\S+\t.+$`)

// agy lists each thinking level of a model as a row of its own, the level
// named in the label and suffixed to the id ("Gemini 3.8 Flash (High)",
// gemini-3.8-flash-high). The base id with --effort reaches the same model.
// The levels are the ones --effort takes and Google's model docs name.
var levelSuffix = regexp.MustCompile(`^(.+) \((Low|Medium|High|Max)\)$`)

// readModels folds the levels of a model into its efforts, so the picker
// offers one model and its levels apart, as for every other CLI.
func readModels(ctx context.Context, command, dir string, vars map[string]string) (catalog.Catalog, error) {
	saved, err := savedModel(vars)
	if err != nil {
		return catalog.Catalog{}, err
	}
	rows, err := catalog.PrintedRows(ctx, command, dir, vars, modelRow)
	if err != nil {
		return catalog.Catalog{}, err
	}
	var cat catalog.Catalog
	seen := map[string]int{}
	for _, row := range rows {
		id, label, _ := strings.Cut(row, "\t")
		base, baseLabel, level := splitLevel(id, label)
		index, ok := seen[base]
		if !ok {
			index = len(cat.Models)
			seen[base] = index
			cat.Models = append(cat.Models, catalog.Model{ID: base, Label: baseLabel})
		}
		if level != "" {
			cat.Models[index].Efforts = append(cat.Models[index].Efforts, level)
		}
		if label == saved {
			cat.Models[index].Default = true
		}
	}
	return cat, nil
}

func splitLevel(id, label string) (base, baseLabel, level string) {
	match := levelSuffix.FindStringSubmatch(label)
	if match == nil {
		return id, label, ""
	}
	level = strings.ToLower(match[2])
	base, ok := strings.CutSuffix(id, "-"+level)
	if !ok {
		return id, label, ""
	}
	return base, match[1], level
}

// savedModel is the label of the model agy starts on, which it keeps in its
// settings once one has been picked.
func savedModel(vars map[string]string) (string, error) {
	home, err := homeDir(vars)
	if err != nil {
		return "", err
	}
	raw, err := os.ReadFile(filepath.Join(home, ".gemini", "antigravity-cli", "settings.json"))
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	var settings struct {
		Model string `json:"model"`
	}
	if err := json.Unmarshal(raw, &settings); err != nil {
		return "", err
	}
	return settings.Model, nil
}

// homeDir is the home of a CLI started under vars. Windows ignores the case
// of a name, so there the last spelling wins, as in the environment
// catalog.StartArgs builds.
func homeDir(vars map[string]string) (string, error) {
	home := vars["HOME"]
	if runtime.GOOS == "windows" {
		home = ""
		for _, name := range slices.Sorted(maps.Keys(vars)) {
			if strings.EqualFold(name, "USERPROFILE") {
				home = vars[name]
			}
		}
	}
	if home != "" {
		return home, nil
	}
	return os.UserHomeDir()
}
