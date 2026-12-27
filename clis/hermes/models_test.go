package hermes

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/YoanWai/agent-manager/internal/catalog"
	"github.com/YoanWai/agent-manager/internal/clitest"
	"github.com/YoanWai/agent-manager/internal/testenv"
)

const probesVar = "HERMES_PROBES"

var fakes = map[string]func() error{
	"hermes":                     func() error { return serveModels("hermes") },
	"hermes-full":                func() error { return serveModels("hermes-full") },
	"hermes-work":                func() error { return serveModels("hermes-work") },
	"hermes-default-probe-fails": func() error { return serveModels("hermes-default-probe-fails") },
}

func serveModels(name string) error {
	parts := clitest.Recorded("serve.json")
	if name != "hermes" {
		addWorkProfile(parts)
	}
	args := os.Args[1:]
	defaultProbe := len(args) >= 2 && args[0] == "-p" && args[1] == "default"
	probe := "active"
	if defaultProbe {
		probe = "default"
		if !slices.Equal(args, []string{"-p", "default", "serve", "--skip-build", "--port", "0", "--isolated"}) {
			return fmt.Errorf("unexpected default probe arguments: %v", args)
		}
	} else if name == "hermes-work" || name == "hermes-default-probe-fails" {
		parts["profiles"] = json.RawMessage(`{"profiles":[{"name":"work","model":"claude-opus-5","provider":"anthropic"}]}`)
		parts["options:default"], parts["options"] = parts["options"], parts["options:work"]
	}
	if err := os.WriteFile(filepath.Join(os.Getenv(probesVar), probe), []byte(strconv.Itoa(os.Getpid())), 0o600); err != nil {
		return err
	}
	token := os.Getenv("HERMES_DASHBOARD_SESSION_TOKEN")
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	fmt.Printf("HERMES_BACKEND_READY port=%d\n", listener.Addr().(*net.TCPAddr).Port)
	return http.Serve(listener, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Hermes-Session-Token") != token {
			http.Error(w, `{"detail":"Unauthorized"}`, http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/api/profiles":
			if defaultProbe && name == "hermes-default-probe-fails" {
				http.Error(w, "profile list unavailable", http.StatusServiceUnavailable)
				return
			}
			_, _ = w.Write(parts["profiles"])
		case "/api/model/options":
			if defaultProbe {
				http.Error(w, "default probe is for profile enumeration only", http.StatusBadRequest)
				return
			}
			if options, ok := parts["options:"+r.URL.Query().Get("profile")]; ok {
				_, _ = w.Write(options)
				return
			}
			_, _ = w.Write(parts["options"])
		default:
			http.NotFound(w, r)
		}
	}))
}

// addWorkProfile gives the recorded hermes a second profile, "work", that
// offers only the anthropic models, for a reader asked per profile.
func addWorkProfile(parts map[string]json.RawMessage) {
	var listed struct {
		Profiles []map[string]any `json:"profiles"`
	}
	var options map[string]any
	if json.Unmarshal(parts["profiles"], &listed) != nil || json.Unmarshal(parts["options"], &options) != nil {
		panic("hermes fixture")
	}
	listed.Profiles = append(listed.Profiles, map[string]any{"name": "work", "model": "claude-opus-5", "provider": "anthropic"})
	var anthropic []any
	for _, row := range options["providers"].([]any) {
		if row.(map[string]any)["slug"] == "anthropic" {
			anthropic = append(anthropic, row)
		}
	}
	options["providers"], options["model"], options["provider"] = anthropic, "claude-opus-5", "anthropic"
	parts["profiles"], _ = json.Marshal(listed)
	parts["options:work"], _ = json.Marshal(options)
}

// readUnderProfile asks under a profile that sets a session token of its own,
// which the one the reader makes up has to replace.
func readUnderProfile(ctx context.Context, command, dir string, vars map[string]string) (catalog.Catalog, error) {
	vars["HERMES_DASHBOARD_SESSION_TOKEN"] = "wrong"
	return readModels(ctx, command, dir, vars)
}

// Hermes lists models per provider, says which reason without naming the
// levels, and scopes the list to each profile.
func TestHermesReadsProfilesAndTypedEfforts(t *testing.T) {
	probes := t.TempDir()
	t.Setenv(probesVar, probes)
	models := []catalog.Model{
		{ID: "claude-fable-5.1", Provider: "anthropic", Label: "Anthropic", EffortTyped: true},
		{ID: "claude-fable-5", Provider: "anthropic", Label: "Anthropic", EffortTyped: true},
		{ID: "claude-opus-5", Provider: "anthropic", Label: "Anthropic", EffortTyped: true},
		{ID: "grok-4.6", Provider: "xai-oauth", Label: "xAI Grok OAuth (SuperGrok / Premium+)", EffortTyped: true, Default: true},
		{ID: "grok-4.7", Provider: "xai-oauth", Label: "xAI Grok OAuth (SuperGrok / Premium+)", EffortTyped: true},
		{ID: "grok-4.20-0309-non-reasoning", Provider: "xai-oauth", Label: "xAI Grok OAuth (SuperGrok / Premium+)"},
	}
	want := catalog.Catalog{Models: models, Profiles: []catalog.Profile{{Name: "default", Detail: "grok-4.6 · xai-oauth", Models: models}}}
	clitest.WantModels(t, readUnderProfile, "hermes", want)
	if key := want.Models[3].Key(); key != "xai-oauth:grok-4.6" {
		t.Fatalf("key = %q", key)
	}
	if _, err := os.Stat(filepath.Join(probes, "default")); !os.IsNotExist(err) {
		t.Fatalf("unexpected second probe: %v", err)
	}
	work := []catalog.Model{
		{ID: "claude-fable-5.1", Provider: "anthropic", Label: "Anthropic", EffortTyped: true},
		{ID: "claude-fable-5", Provider: "anthropic", Label: "Anthropic", EffortTyped: true},
		{ID: "claude-opus-5", Provider: "anthropic", Label: "Anthropic", EffortTyped: true, Default: true},
	}
	want.Profiles = append(want.Profiles, catalog.Profile{Name: "work", Detail: "claude-opus-5 · anthropic", Models: work})
	clitest.WantModels(t, readUnderProfile, "hermes-full", want)
	if _, err := os.Stat(filepath.Join(probes, "default")); !os.IsNotExist(err) {
		t.Fatalf("unexpected second probe for a complete profile list: %v", err)
	}
	want.Models = work
	clitest.WantModels(t, readUnderProfile, "hermes-work", want, "serve", "--skip-build", "--port", "0", "--isolated")
}

func TestHermesDefaultProbeFailureReturnsNoCatalogAndStopsBothProbes(t *testing.T) {
	probes := t.TempDir()
	t.Setenv(probesVar, probes)
	got, err := clitest.Models(t, readUnderProfile, "hermes-default-probe-fails", "serve", "--skip-build", "--port", "0", "--isolated")
	if err == nil || !strings.Contains(err.Error(), "list Hermes profiles from default probe: GET /api/profiles: 503") || !reflect.DeepEqual(got, catalog.Catalog{}) {
		t.Fatalf("Fetch = %+v, %v", got, err)
	}
	for _, name := range []string{"active", "default"} {
		raw, err := os.ReadFile(filepath.Join(probes, name))
		if err != nil {
			t.Fatal(err)
		}
		pid, err := strconv.Atoi(string(raw))
		if err != nil {
			t.Fatalf("%s probe pid %q is invalid: %v", name, raw, err)
		}
		if !testenv.WaitFor(2*time.Second, func() bool { return !testenv.ProcessAlive(pid) }) {
			t.Fatalf("%s probe pid %d (%q) still alive after Fetch returned", name, pid, raw)
		}
	}
}
