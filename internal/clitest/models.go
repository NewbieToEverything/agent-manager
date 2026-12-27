package clitest

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/YoanWai/agent-manager/internal/catalog"
	"github.com/YoanWai/agent-manager/internal/testenv"
)

const (
	fakeVar     = "CLITEST_FAKE"
	testdataVar = "CLITEST_TESTDATA"
)

func runFake(name string, fakes map[string]func() error) error {
	fake, known := fakes[name]
	if !known {
		return fmt.Errorf("no fake named %q", name)
	}
	return fake()
}

// Models reads what the stand-in CLI named fake offers, over a real process
// replaying what the CLI answered when it was recorded into testdata/models.
// The environment profile alone names the fake, so a reader that drops the
// profile starts a process that fails.
func Models(t *testing.T, read catalog.Reader, fake string, args ...string) (catalog.Catalog, error) {
	t.Helper()
	return ModelsUnder(t, read, fake, nil, args...)
}

// ModelsUnder is Models under a profile that also sets vars.
func ModelsUnder(t *testing.T, read catalog.Reader, fake string, vars map[string]string, args ...string) (catalog.Catalog, error) {
	t.Helper()
	testdata, err := filepath.Abs(filepath.Join("testdata", "models"))
	testenv.Must(t, err)
	t.Setenv(fakeVar, "no profile")
	profile := map[string]string{fakeVar: fake, testdataVar: testdata}
	maps.Copy(profile, vars)
	return catalog.Fetch(context.Background(), read, strings.Join(append([]string{os.Args[0]}, args...), " "), t.TempDir(), profile)
}

// WantModels fails the test unless the stand-in CLI named fake, started with
// args, offers want.
func WantModels(t *testing.T, read catalog.Reader, fake string, want catalog.Catalog, args ...string) {
	t.Helper()
	t.Run(fake, func(t *testing.T) {
		t.Helper()
		got, err := Models(t, read, fake, args...)
		if err != nil {
			t.Fatalf("Fetch: %v", err)
		}
		if !reflect.DeepEqual(got, want) {
			gotText, _ := json.MarshalIndent(got, "", " ")
			wantText, _ := json.MarshalIndent(want, "", " ")
			t.Fatalf("catalog =\n%s\nwant\n%s", gotText, wantText)
		}
	})
}

// Request is one line a reader sends a stand-in CLI.
type Request struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
	Type   string          `json:"type"`
	Error  json.RawMessage `json:"error"`
	// pi's commands carry their arguments beside the type.
	Provider string `json:"provider"`
	ModelID  string `json:"modelId"`
}

// ServeLines answers each request line with what reply returns; a nil
// answer sends nothing.
func ServeLines(reply func(Request) any) error {
	in := bufio.NewScanner(os.Stdin)
	in.Buffer(make([]byte, 1<<20), 1<<20)
	for in.Scan() {
		var request Request
		if err := json.Unmarshal(in.Bytes(), &request); err != nil {
			return err
		}
		if answer := reply(request); answer != nil {
			WriteLine(answer)
		}
	}
	return in.Err()
}

// ServePi answers pi's calls, which omp takes too.
func ServePi() error {
	parts := Recorded("rpc.json")
	var levels map[string][]string
	if err := json.Unmarshal(parts["levels"], &levels); err != nil {
		return err
	}
	current := ""
	return ServeLines(func(request Request) any {
		var id string
		_ = json.Unmarshal(request.ID, &id)
		respond := func(data any) map[string]any {
			return map[string]any{"id": id, "type": "response", "command": request.Type, "success": true, "data": data}
		}
		switch request.Type {
		case "get_available_models":
			return respond(map[string]any{"models": parts["models"]})
		case "get_state":
			return respond(map[string]any{"model": parts["state_model"], "thinkingLevel": "medium"})
		case "set_model":
			current = request.Provider + "/" + request.ModelID
			return respond(map[string]any{"id": request.ModelID})
		case "get_available_thinking_levels":
			return respond(map[string]any{"levels": levels[current]})
		}
		return nil
	})
}

func WriteLine(value any) {
	line, err := json.Marshal(value)
	if err != nil {
		panic(err)
	}
	fmt.Println(string(line))
}

// Result is the JSON-RPC answer to request.
func Result(request Request, value any) map[string]any {
	return map[string]any{"jsonrpc": "2.0", "id": request.ID, "result": value}
}

// Refusal is the JSON-RPC error answering request.
func Refusal(request Request, code int, message string) map[string]any {
	return map[string]any{"jsonrpc": "2.0", "id": request.ID, "error": map[string]any{"code": code, "message": message}}
}

// Recorded is a stand-in CLI's recorded answer, by its top-level fields.
func Recorded(name string) map[string]json.RawMessage {
	raw, err := os.ReadFile(filepath.Join(os.Getenv(testdataVar), name))
	if err != nil {
		panic(err)
	}
	var parts map[string]json.RawMessage
	if err := json.Unmarshal(raw, &parts); err != nil {
		panic(err)
	}
	return parts
}

// PrintRecorded copies a recorded answer to out, as the CLI printed it.
func PrintRecorded(out *os.File, name string) error {
	raw, err := os.ReadFile(filepath.Join(os.Getenv(testdataVar), name))
	if err != nil {
		return err
	}
	_, err = out.Write(raw)
	return err
}
