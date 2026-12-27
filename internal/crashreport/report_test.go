package crashreport

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/YoanWai/agent-manager/clis"
	"github.com/YoanWai/agent-manager/internal/testenv"
	"github.com/getsentry/sentry-go"
)

type memoryTransport struct {
	options sentry.ClientOptions
	events  []*sentry.Event
	flush   time.Duration
	flushed bool
}

func (transport *memoryTransport) Configure(options sentry.ClientOptions) {
	transport.options = options
}
func (transport *memoryTransport) SendEvent(event *sentry.Event) {
	transport.events = append(transport.events, event)
}
func (transport *memoryTransport) Flush(timeout time.Duration) bool {
	transport.flushed = true
	transport.flush = timeout
	return true
}
func (transport *memoryTransport) FlushWithContext(ctx context.Context) bool {
	deadline, set := ctx.Deadline()
	transport.flushed = set
	transport.flush = time.Until(deadline)
	return true
}
func (transport *memoryTransport) Close() {}

func TestConsent(t *testing.T) {
	for _, test := range []struct {
		name, env       string
		config, enabled bool
	}{
		{name: "default"}, {name: "config", config: true, enabled: true},
		{name: "one", env: "1", enabled: true}, {name: "true", env: "true", enabled: true},
		{name: "zero", env: "0", config: true}, {name: "false", env: "false", config: true},
		{name: "invalid", env: "yes", config: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Setenv("AGENT_MANAGER_SENTRY_DSN", "")
			t.Setenv("AGENT_MANAGER_CRASH_REPORTS", test.env)
			if test.env == "" {
				testenv.Must(t, os.Unsetenv("AGENT_MANAGER_CRASH_REPORTS"))
			}
			reads := 0
			reporter := New("1.2.3", func() (bool, error) { reads++; return test.config, nil })
			transport := &memoryTransport{}
			reporter.transport = transport
			if len(transport.events) != 0 || transport.options.Dsn != "" {
				t.Fatal("initialized before a panic")
			}
			reporter.Capture()
			reporter.Capture()
			want := 0
			if test.enabled {
				want = 1
			}
			if len(transport.events) != want {
				t.Fatalf("events = %d, want %d", len(transport.events), want)
			}
			if !test.enabled && transport.options.Dsn != "" {
				t.Fatal("disabled reporter initialized SDK")
			}
			if test.enabled && (transport.options.Dsn != DefaultDSN || (!transport.flushed || transport.flush > 2*time.Second)) {
				t.Fatal("DSN or flush timeout differs")
			}
			if test.env != "" && reads != 0 {
				t.Fatal("environment override read config")
			}
		})
	}
}

func TestDSNOverrideAndRepanic(t *testing.T) {
	t.Setenv("AGENT_MANAGER_CRASH_REPORTS", "true")
	t.Setenv("AGENT_MANAGER_SENTRY_DSN", "https://public@example.invalid/42")
	reporter := New("1.2.3", func() (bool, error) { return false, errors.New("must not read") })
	transport := &memoryTransport{}
	reporter.transport = transport
	original := errors.New("private panic")
	func() {
		defer func() {
			if recover() != original {
				t.Error("panic identity changed")
			}
		}()
		defer reporter.Repanic()
		panic(original)
	}()
	reporter.Capture()
	if len(transport.events) != 1 || transport.options.Dsn != "https://public@example.invalid/42" {
		t.Fatal("panic was not captured exactly once with override")
	}
	if transport.options.EnableTracing || transport.options.MaxBreadcrumbs != -1 {
		t.Fatal("unexpected data collection")
	}
	frames := transport.events[0].Exception[0].Stacktrace.Frames
	foundSource := false
	for _, frame := range frames {
		if frame.AbsPath != "" {
			t.Fatal("absolute source path leaked")
		}
		if frame.Filename == "internal/crashreport/report_test.go" {
			foundSource = true
		}
	}
	if !foundSource {
		t.Fatal("repo-relative panic source missing")
	}
}

func TestScrubAllowlist(t *testing.T) {
	reporter := New("1.2.3", nil)
	home, err := os.UserHomeDir()
	testenv.Must(t, err)
	work, err := os.Getwd()
	testenv.Must(t, err)
	hostname, err := os.Hostname()
	testenv.Must(t, err)
	secret := strings.Join([]string{home, work, hostname, "/Users/alice/private", "/home/alice/private", `C:\Users\alice\private`, "session-private", "socket-private", "%42", "window-private", "--token=secret", "alice@example.invalid", "sk-private-token"}, " ")
	event := &sentry.Event{
		Message: secret, ServerName: secret, Release: secret, Environment: secret, Transaction: secret,
		User: sentry.User{Email: secret, IPAddress: secret}, Request: &sentry.Request{URL: secret},
		Contexts:    map[string]sentry.Context{"device": {"name": secret}, "runtime": {"secret": secret}},
		Tags:        map[string]string{"secret": secret},
		Breadcrumbs: []*sentry.Breadcrumb{{Message: secret, Data: map[string]any{"secret": secret}}},
		Modules:     map[string]string{secret: secret}, Attachments: []*sentry.Attachment{{Filename: secret}},
		Exception: []sentry.Exception{{Type: secret, Value: secret, Stacktrace: &sentry.Stacktrace{Frames: []sentry.Frame{
			{Function: secret, Module: secret, Filename: secret, AbsPath: secret, Vars: map[string]any{"secret": secret}},
			{Module: "github.com/YoanWai/agent-manager/internal/ui", Function: "(*Model).Update", Lineno: 42, Filename: secret, AbsPath: secret, Vars: map[string]any{"secret": secret}, ContextLine: secret},
		}}}},
	}
	clean := reporter.scrub(event, nil)
	payload, err := json.Marshal(clean)
	testenv.Must(t, err)
	for _, private := range []string{home, work, hostname, "alice", "session-private", "socket-private", "%42", "window-private", "--token", "sk-private-token", "secret"} {
		if strings.Contains(string(payload), private) {
			t.Errorf("payload leaks %q", private)
		}
	}
	if len(clean.Exception[0].Stacktrace.Frames) != 1 || clean.Exception[0].Stacktrace.Frames[0].Lineno != 42 {
		t.Fatal("safe program location lost")
	}
	if len(clean.Tags) != 3 || len(clean.Contexts) != 2 {
		t.Fatal("unexpected metadata")
	}
}

func TestBuildEnvironment(t *testing.T) {
	t.Setenv("AGENT_MANAGER_CRASH_REPORTS", "1")
	t.Setenv("AGENT_MANAGER_SENTRY_DSN", "https://public@example.invalid/42")
	t.Setenv("SENTRY_ENVIRONMENT", "private-environment")
	for _, test := range []struct{ version, environment string }{
		{"1.2.3", "release"}, {"nightly-abcdef01", "release"},
		{"dev", "dev"}, {"1.2.3-2-gabcdef01-dirty", "dev"},
	} {
		t.Run(test.version, func(t *testing.T) {
			reporter := New(test.version, nil)
			transport := &memoryTransport{}
			reporter.transport = transport
			reporter.Capture()
			if len(transport.events) != 1 {
				t.Fatal("panic event missing")
			}
			event := transport.events[0]
			if transport.options.Environment != test.environment || event.Environment != test.environment {
				t.Fatalf("environment = %q / %q, want %q", transport.options.Environment, event.Environment, test.environment)
			}
			if transport.options.Release != test.version || event.Release != test.version {
				t.Fatal("application version changed")
			}
		})
	}
}

func TestAgentNamesAreOmitted(t *testing.T) {
	cfg, err := clis.Default()
	testenv.Must(t, err)
	private := append(cfg.CLINames(), "private-agent-name", "private-session-name")
	secret := strings.Join(private, " ")
	reporter := New("1.2.3", nil)
	event := &sentry.Event{
		Message: secret, Transaction: secret,
		Tags:        map[string]string{"agent": secret},
		Contexts:    map[string]sentry.Context{"session": {"name": secret}},
		Breadcrumbs: []*sentry.Breadcrumb{{Message: secret}},
		Exception: []sentry.Exception{{Type: secret, Value: secret, Stacktrace: &sentry.Stacktrace{Frames: []sentry.Frame{
			{Function: secret, Module: secret, Filename: secret, AbsPath: secret, Vars: map[string]any{"agent": secret}},
		}}}},
	}
	clean := reporter.scrub(event, nil)
	payload, err := json.Marshal(clean)
	testenv.Must(t, err)
	for _, name := range private {
		if strings.Contains(string(payload), name) {
			t.Errorf("payload leaks agent or session name %q", name)
		}
	}
}

func TestStackIdentifiersArePreserved(t *testing.T) {
	reporter := New("1.2.3", nil)
	for _, function := range []string{"pick", "api", "Pipeline", "compose", "complete", "terminal", "ClaudeTranscriptPath"} {
		event := &sentry.Event{Exception: []sentry.Exception{{Stacktrace: &sentry.Stacktrace{Frames: []sentry.Frame{
			{Module: "main", Function: function, Filename: "main.go", Lineno: 42},
		}}}}}
		clean := reporter.scrub(event, nil)
		frame := clean.Exception[0].Stacktrace.Frames[0]
		if frame.Function != "main."+function || frame.Filename != "main.go" || frame.Lineno != 42 {
			t.Fatalf("stack identifier changed: %+v", frame)
		}
	}
}

func TestRelativeFilename(t *testing.T) {
	const module = "github.com/YoanWai/agent-manager/internal/ui"
	for _, test := range []struct{ name, root, filename, want string }{
		{"linux", "/home/builder/private/checkout", "/home/builder/private/checkout/internal/ui/updates.go", "internal/ui/updates.go"},
		{"macos", "/Users/builder/private/checkout", "/Users/builder/private/checkout/internal/ui/updates.go", "internal/ui/updates.go"},
		{"windows", `C:\Users\builder\private\checkout`, `C:\Users\builder\private\checkout\internal\ui\updates.go`, "internal/ui/updates.go"},
		{"module", "/unused", "github.com/YoanWai/agent-manager/internal/ui/updates.go", "internal/ui/updates.go"},
		{"module-prefix", "/unused", "/home/builder/go/src/github.com/YoanWai/agent-manager/internal/ui/updates.go", "internal/ui/updates.go"},
		{"relative", "/unused", "internal/ui/updates.go", "internal/ui/updates.go"},
		{"unrelated", "/build/checkout", "/home/private/internal/ui/updates.go", ""},
		{"sibling", "/build/checkout", "/build/checkout-private/internal/ui/updates.go", ""},
		{"traversal", "/build/checkout", "/build/checkout/internal/ui/../../private.go", ""},
		{"other-package", "/build/checkout", "/build/checkout/internal/config/config.go", ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			for _, frame := range []sentry.Frame{{Module: module, AbsPath: test.filename}, {Module: module, Filename: test.filename}} {
				if got := relativeFilename(frame, test.root); got != test.want {
					t.Fatalf("filename = %q, want %q", got, test.want)
				}
			}
		})
	}
}

func TestScrubKeepsRepoRelativeFilename(t *testing.T) {
	_, source, _, _ := runtime.Caller(0)
	root := strings.TrimSuffix(strings.ReplaceAll(source, `\`, "/"), "/internal/crashreport/report_test.go")
	reporter := New("1.2.3", nil)
	event := &sentry.Event{Exception: []sentry.Exception{{Stacktrace: &sentry.Stacktrace{Frames: []sentry.Frame{
		{Module: "github.com/YoanWai/agent-manager/internal/ui", Function: "(*Model).Update", AbsPath: root + "/internal/ui/updates.go", Lineno: 42},
		{Module: "main", Function: "main", AbsPath: root + "/main.go", Lineno: 43},
		{Module: "github.com/YoanWai/agent-manager/clis/command-code", Function: "addMod", AbsPath: root + "/clis/command-code/launch.go", Lineno: 44},
	}}}}}
	clean := reporter.scrub(event, nil)
	frames := clean.Exception[0].Stacktrace.Frames
	for index, want := range []string{"internal/ui/updates.go", "main.go", "clis/command-code/launch.go"} {
		if frames[index].Filename != want || frames[index].AbsPath != "" {
			t.Fatalf("frame = %+v", frames[index])
		}
	}
	payload, err := json.Marshal(clean)
	testenv.Must(t, err)
	// Under -trimpath the root is the module path, which every function name
	// carries, so only an absolute root must be absent from the whole payload.
	if filepath.IsAbs(root) && strings.Contains(string(payload), root) {
		t.Fatalf("build checkout leaked: %s", root)
	}
	for _, absolute := range []string{root + "/internal/ui/updates.go", root + "/main.go", root + "/clis/command-code/launch.go"} {
		if strings.Contains(string(payload), absolute) {
			t.Fatalf("build checkout leaked: %s", absolute)
		}
	}
}
