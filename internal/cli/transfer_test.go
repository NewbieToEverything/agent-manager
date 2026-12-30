package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/YoanWai/agent-manager/internal/store"

	"github.com/YoanWai/agent-manager/internal/testenv"
)

func TestExportImportFilesAndStreams(t *testing.T) {
	for _, fileMode := range []bool{false, true} {
		name := "stream"
		if fileMode {
			name = "file"
		}
		t.Run(name, func(t *testing.T) {
			source := t.TempDir()
			st := settingsStore(t, source)
			testenv.Must(t, st.SetEditor("editor --token private-value"))
			testenv.Must(t, st.SaveSessionPreset("", store.SessionPreset{Name: "review", Instructions: "Review carefully"}))
			testenv.Must(t, st.AddGroup("project", "/source/project", "on", "main", ""))
			testenv.Must(t, st.AddConnection(store.Connection{Name: "remote", Destination: "user@host"}))
			var exported, warnings bytes.Buffer
			var args []string
			if fileMode {
				args = []string{filepath.Join(t.TempDir(), "config.json")}
			}
			testenv.Must(t, runExport(&exported, &warnings, sampleSpecs, args, source))
			if !strings.Contains(warnings.String(), "secrets") || !strings.Contains(warnings.String(), "excludes sessions") {
				t.Fatalf("warnings = %s", &warnings)
			}
			if strings.Contains(warnings.String(), "private-value") {
				t.Fatal("warning exposed a value")
			}
			if fileMode {
				info, err := os.Stat(args[0])
				testenv.Must(t, err)
				if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
					t.Fatalf("mode = %v", info.Mode())
				}
				if err := runExport(io.Discard, io.Discard, sampleSpecs, args, source); !errors.Is(err, os.ErrExist) {
					t.Fatalf("overwrite = %v", err)
				}
			} else if !json.Valid(exported.Bytes()) {
				t.Fatalf("stdout is not JSON: %s", &exported)
			}
			target := t.TempDir()
			var imported bytes.Buffer
			testenv.Must(t, runImport(&imported, &exported, sampleSpecs, args, target))
			restored := settingsStore(t, target)
			editor, err := restored.Editor()
			if err != nil || editor != "editor --token private-value" {
				t.Fatalf("editor = %q, %v", editor, err)
			}
			presets, err := restored.SessionPresets()
			if err != nil || len(presets) != 1 {
				t.Fatalf("presets = %#v, %v", presets, err)
			}
			if !strings.Contains(imported.String(), "1 settings, 1 presets, 1 groups and 1 SSH connections") {
				t.Fatalf("summary = %s", &imported)
			}
		})
	}
}

func TestTransferRejectsMisspelledFlagsBeforeOpeningFiles(t *testing.T) {
	t.Chdir(t.TempDir())
	dir := filepath.Join(t.TempDir(), "profile")
	for _, args := range [][]string{
		{"--setings"}, {"--setings", "--groups"}, {"--groups", "--setings"},
		{"-setings"}, {"--setings=true"}, {"--setings", "--"},
	} {
		var out, warnings bytes.Buffer
		if err := runExport(&out, &warnings, sampleSpecs, args, dir); err == nil || !strings.Contains(err.Error(), "setings") {
			t.Fatalf("export %q: %v", args, err)
		}
		if err := runImport(&out, nil, sampleSpecs, args, dir); err == nil || !strings.Contains(err.Error(), "setings") || errors.Is(err, os.ErrNotExist) {
			t.Fatalf("import %q: %v", args, err)
		}
		if out.Len() != 0 || warnings.Len() != 0 {
			t.Fatalf("%q: unexpected output %q, warnings %q", args, &out, &warnings)
		}
	}
	if files, err := os.ReadDir("."); err != nil || len(files) != 0 {
		t.Fatalf("unexpected export files: %v, %v", files, err)
	}
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("invalid option touched profile: %v", err)
	}
}

func TestTransferLiteralPathAndStream(t *testing.T) {
	t.Chdir(t.TempDir())
	source, target := t.TempDir(), t.TempDir()
	testenv.Must(t, settingsStore(t, source).SetEditor("code"))
	args := []string{"--settings", "--", "--setings"}
	testenv.Must(t, runExport(io.Discard, io.Discard, sampleSpecs, args, source))
	testenv.Must(t, runImport(io.Discard, nil, sampleSpecs, args, target))
	for _, args := range [][]string{{"--settings", "-"}, {"-", "--settings"}, {"--settings=true"}} {
		var out bytes.Buffer
		testenv.Must(t, runExport(&out, io.Discard, sampleSpecs, args, target))
		if !json.Valid(out.Bytes()) || !strings.Contains(out.String(), "code") {
			t.Fatalf("export %q: %s", args, &out)
		}
	}
}

func TestTransferSectionSelection(t *testing.T) {
	source := t.TempDir()
	st := settingsStore(t, source)
	testenv.Must(t, st.SetEditor("code"))
	testenv.Must(t, st.SaveSessionPreset("", store.SessionPreset{Name: "review", Instructions: "Review"}))
	testenv.Must(t, st.AddGroup("project", "/project", "", "", ""))
	testenv.Must(t, st.AddConnection(store.Connection{Name: "server", Destination: "host"}))
	for _, section := range []string{"settings", "presets", "groups", "connections"} {
		t.Run(section, func(t *testing.T) {
			var out bytes.Buffer
			testenv.Must(t, runExport(&out, io.Discard, sampleSpecs, []string{"--" + section}, source))
			var fields map[string]json.RawMessage
			testenv.Must(t, json.Unmarshal(out.Bytes(), &fields))
			if len(fields) != 2 || fields[section] == nil {
				t.Fatalf("fields = %#v", fields)
			}
			out.Reset()
			testenv.Must(t, runExport(&out, io.Discard, sampleSpecs, nil, source))
			target := t.TempDir()
			testenv.Must(t, runImport(io.Discard, &out, sampleSpecs, []string{"--" + section}, target))
			var imported bytes.Buffer
			testenv.Must(t, runExport(&imported, io.Discard, sampleSpecs, nil, target))
			fields = nil
			testenv.Must(t, json.Unmarshal(imported.Bytes(), &fields))
			if len(fields) != 2 || fields[section] == nil {
				t.Fatalf("imported = %#v", fields)
			}
		})
	}
}

func TestImportRejectsMalformedDocuments(t *testing.T) {
	for _, input := range []string{`{`, `null`, `{}`, `{"version":1,"sessions":[]}`, `{"version":1} {}`, `{"version":1} trailing`, `{"version":1,"settings":{"pane_size":"1x1"}}`} {
		t.Run(input, func(t *testing.T) {
			dir := t.TempDir()
			st := settingsStore(t, dir)
			testenv.Must(t, st.SetEditor("keep-me"))
			if err := runImport(io.Discard, strings.NewReader(input), sampleSpecs, nil, dir); err == nil {
				t.Fatal("invalid import succeeded")
			}
			editor, err := st.Editor()
			if err != nil || editor != "keep-me" {
				t.Fatalf("editor = %q, %v", editor, err)
			}
		})
	}
}

func TestTransferHelpDoesNotOpenStore(t *testing.T) {
	for _, name := range []string{"export", "import"} {
		var out bytes.Buffer
		dir := filepath.Join(t.TempDir(), "absent")
		var err error
		if name == "export" {
			err = runExport(&out, io.Discard, sampleSpecs, []string{"--help"}, dir)
		} else {
			err = runImport(&out, strings.NewReader(""), sampleSpecs, []string{"--help"}, dir)
		}
		if !errors.Is(err, ErrUsageShown) || !strings.Contains(out.String(), configurationScope) {
			t.Fatalf("help = %s, %v", &out, err)
		}
		if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("help created the store: %v", err)
		}
	}
}
