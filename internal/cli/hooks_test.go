package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/YoanWai/agent-manager/internal/lifecyclehook"
	"github.com/YoanWai/agent-manager/internal/store"

	"github.com/YoanWai/agent-manager/internal/testenv"
)

func TestHooksJSONReportsTheFileAndAMissingFile(t *testing.T) {
	dir := t.TempDir()
	var out bytes.Buffer
	testenv.Must(t, runHooks(&out, []string{"--json"}, dir))
	var missing hooksReport
	testenv.Must(t, json.Unmarshal(out.Bytes(), &missing))
	if missing.Found || missing.Error != "" || !strings.HasSuffix(missing.Path, "hooks.toml") || len(missing.Events) == 0 {
		t.Fatalf("missing file = %+v", missing)
	}

	body := "schema_version = 1\n\n[[hooks.notification]]\ncommand = [\"sh\", \"-c\", \"true\"]\ntimeout = \"15s\"\n"
	testenv.Must(t, os.WriteFile(filepath.Join(dir, "hooks.toml"), []byte(body), 0o600))
	st, err := store.Open(filepath.Join(dir, "state.db"))
	testenv.Must(t, err)
	fingerprint := lifecyclehook.Fingerprint("notification", []string{"sh", "-c", "true"})
	if _, err := st.ClaimHookShown(fingerprint); err != nil {
		t.Fatal(err)
	}
	testenv.Must(t, st.AddHookFailure(store.HookFailure{At: time.Date(2026, 11, 11, 12, 2, 11, 0, time.UTC), Event: "session_state", Command: "sh", Reason: "exit status 22"}))
	st.Close()

	out.Reset()
	testenv.Must(t, runHooks(&out, []string{"--json"}, dir))
	var report hooksReport
	testenv.Must(t, json.Unmarshal(out.Bytes(), &report))
	if !report.Found || report.SchemaVersion != 1 || len(report.Hooks) != 1 || !report.Hooks[0].Shown || report.Hooks[0].Event != "notification" || report.Hooks[0].Timeout != "15s" {
		t.Fatalf("report = %+v", report)
	}
	if len(report.Failures) != 1 || report.Failures[0].Command != "sh" || report.Failures[0].Reason != "exit status 22" {
		t.Fatalf("failures = %+v", report.Failures)
	}

	out.Reset()
	testenv.Must(t, runHooks(&out, nil, dir))
	failedAt := time.Date(2026, 11, 11, 12, 2, 11, 0, time.UTC).Local().Format(time.RFC3339)
	for _, want := range []string{"found", "true", "session_state", "shown", "exit status 22", failedAt} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("text lacks %q:\n%s", want, out.String())
		}
	}

	testenv.Must(t, os.WriteFile(filepath.Join(dir, "hooks.toml"), []byte("schema_version = 9\n"), 0o600))
	out.Reset()
	err = runHooks(&out, []string{"--json"}, dir)
	if err == nil {
		t.Fatal("a refused file exited 0")
	}
	var refused hooksReport
	if jsonErr := json.Unmarshal(out.Bytes(), &refused); jsonErr != nil || refused.Error == "" || !strings.Contains(refused.Error, "schema_version") {
		t.Fatalf("refused = %+v, %v", refused, jsonErr)
	}
}
