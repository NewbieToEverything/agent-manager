package agentsession

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/YoanWai/agent-manager/internal/testenv"
)

func TestSavedFindsAConversationOnlyWhereTheToolKeepsIt(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	for _, name := range []string{"CLAUDE_CONFIG_DIR", "GROK_HOME", "PI_CODING_AGENT_DIR", "PI_CODING_AGENT_SESSION_DIR", "CODEX_HOME"} {
		t.Setenv(name, "")
	}
	cwd, elsewhere := resolvePath(t.TempDir()), resolvePath(t.TempDir())
	claudeDir, grokDir, piDir, codexDir := t.TempDir(), t.TempDir(), t.TempDir(), t.TempDir()
	writeFile(t, filepath.Join(claudeDir, "projects", claudeProjectSlug(cwd), "conv-claude.jsonl"), "{}\n", time.Now())
	writeFile(t, filepath.Join(grokDir, "sessions", url.QueryEscape(cwd), "conv-grok", "summary.json"), `{"info":{"id":"conv-grok","cwd":`+jsonString(cwd)+`}}`, time.Now())
	writeFile(t, filepath.Join(piDir, "sessions", piCwdKey(cwd), "2026-10-29T00-00-00_conv-pi.jsonl"), "{}\n", time.Now())
	writeFile(t, filepath.Join(codexDir, "sessions", "rollout-1.jsonl"), `{"type":"session_meta","payload":{"session_id":"conv-codex","cwd":`+jsonString(cwd)+`}}`+"\n", time.Now())
	env := Env{"CLAUDE_CONFIG_DIR": claudeDir, "GROK_HOME": grokDir, "PI_CODING_AGENT_DIR": piDir, "CODEX_HOME": codexDir}

	for _, tc := range []struct{ store, report, id string }{
		{"", "claude", "conv-claude"},
		{"", "grok", "conv-grok"},
		{"", "pi", "conv-pi"},
		{"codex", "codex", "conv-codex"},
	} {
		if saved, err := Saved(tc.store, tc.report, tc.id, Launch{Cwd: cwd, Env: env}); err != nil || !saved {
			t.Errorf("%s in its own directory = %v %v, want saved", tc.id, saved, err)
		}
		if saved, err := Saved(tc.store, tc.report, tc.id, Launch{Cwd: elsewhere, Env: env}); err != nil || saved {
			t.Errorf("%s in another directory = %v %v, want not saved", tc.id, saved, err)
		}
		if saved, err := Saved(tc.store, tc.report, "conv-missing", Launch{Cwd: cwd, Env: env}); err != nil || saved {
			t.Errorf("a missing %s conversation = %v %v, want not saved", tc.report, saved, err)
		}
		if saved, _ := Saved(tc.store, tc.report, tc.id, Launch{Cwd: cwd}); saved {
			t.Errorf("%s found without the launch environment that points at its store", tc.id)
		}
	}
	writeFile(t, filepath.Join(grokDir, "sessions", "x", "conv-torn", "summary.json"), "{", time.Now())
	if _, err := Saved("", "grok", "conv-torn", Launch{Cwd: cwd, Env: env}); err == nil {
		t.Error("a summary.json grok left unreadable reported no error")
	}
	if _, err := Saved("", "none", "conv-1", Launch{Cwd: cwd, Env: env}); !errors.Is(err, ErrNoStore) {
		t.Fatalf("a tool with no store reader = %v, want ErrNoStore", err)
	}
}

func TestSavedReadsTheHomeAndProfileTheLaunchSelects(t *testing.T) {
	for _, name := range []string{"HERMES_HOME", "GEMINI_CLI_HOME", "CLAUDE_CONFIG_DIR"} {
		t.Setenv(name, "")
	}
	cwd := resolvePath(t.TempDir())
	launchHome, geminiHome, hermesHome := t.TempDir(), t.TempDir(), t.TempDir()
	writeFile(t, filepath.Join(launchHome, ".claude", "projects", claudeProjectSlug(cwd), "conv-claude.jsonl"), "{}\n", time.Now())
	writeFile(t, filepath.Join(geminiHome, ".gemini", "tmp", "w", "chats", "session-1.jsonl"), `{"sessionId":"conv-gemini","projectHash":"`+geminiProjectHash(cwd)+`"}`+"\n", time.Now())
	writeHermesStoreAt(t, filepath.Join(hermesHome, "profiles", "work", "state.db"), hermesRow{id: "conv-hermes", source: "cli", cwd: cwd, started: time.Now()})
	homeVariable := "HOME"
	if runtime.GOOS == "windows" {
		homeVariable = "USERPROFILE"
	}
	for _, tc := range []struct {
		store, report, id string
		launch            Launch
	}{
		{"", "claude", "conv-claude", Launch{Cwd: cwd, Env: Env{homeVariable: launchHome}}},
		{"gemini", "gemini", "conv-gemini", Launch{Cwd: cwd, Env: Env{"GEMINI_CLI_HOME": geminiHome}}},
		{"hermes", "hermes", "conv-hermes", Launch{Cwd: cwd, Env: Env{"HERMES_HOME": hermesHome}, Profile: "work"}},
	} {
		if saved, err := Saved(tc.store, tc.report, tc.id, tc.launch); err != nil || !saved {
			t.Errorf("%s under %+v = %v %v, want saved", tc.id, tc.launch, saved, err)
		}
	}
	if saved, _ := Saved("hermes", "hermes", "conv-hermes", Launch{Cwd: cwd, Env: Env{"HERMES_HOME": hermesHome}}); saved {
		t.Error("a hermes conversation saved under profile work was found under the default profile")
	}
}

func TestEnvCommandRunsTheExecutableOnTheLaunchPath(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in executable is a POSIX script")
	}
	launchBin, managerBin := t.TempDir(), t.TempDir()
	for dir, says := range map[string]string{launchBin: "launch", managerBin: "manager"} {
		writeFile(t, filepath.Join(dir, "opencode"), "#!/bin/sh\necho "+says+"\n", time.Now())
		testenv.Must(t, os.Chmod(filepath.Join(dir, "opencode"), 0o755))
	}
	t.Setenv("PATH", managerBin+string(os.PathListSeparator)+os.Getenv("PATH"))
	out, err := Env{"PATH": launchBin}.command(context.Background(), "opencode").Output()
	if err != nil || strings.TrimSpace(string(out)) != "launch" {
		t.Fatalf("command ran %q (%v), want the launch PATH's opencode", out, err)
	}
	if out, err := (Env{"PATH": "relative" + string(os.PathListSeparator) + t.TempDir()}).command(context.Background(), "opencode").Output(); !errors.Is(err, exec.ErrNotFound) {
		t.Fatalf("a launch PATH without opencode ran %q (%v), want not found", out, err)
	}
}

type opencodeReply struct {
	stdout, stderr string
	exit           int
}

func opencodeSessionGetJSON(id, dir string) string {
	return `{"data":{"id":` + jsonString(id) + `,"projectID":"global","location":{"directory":` + jsonString(dir) + `}}}`
}

func opencodeListJSON(id, dir string) string {
	return `[{"id":` + jsonString(id) + `,"directory":` + jsonString(dir) + `,"updated":123}]`
}

func opencodeScriptEnv(t *testing.T, get, list opencodeReply) Env {
	t.Helper()
	quote := func(value string) string { return "'" + strings.ReplaceAll(value, "'", "'\"'\"'") + "'" }
	script := fmt.Sprintf(`#!/bin/sh
case "$*" in
'api --standalone session.get --param sessionID=ses_saved')
printf '%%s\n' %s
printf '%%s\n' %s >&2
exit %d
;;
'session list --format json --standalone')
printf '%%s\n' %s
printf '%%s\n' %s >&2
exit %d
;;
*)
printf 'unexpected args: %%s\n' "$*" >&2
exit 99
;;
esac
`, quote(get.stdout), quote(get.stderr), get.exit, quote(list.stdout), quote(list.stderr), list.exit)
	bin := t.TempDir()
	path := filepath.Join(bin, "opencode")
	testenv.Must(t, os.WriteFile(path, []byte(script), 0o755))
	return Env{"PATH": bin}
}

func TestSavedOpencodeSessionGetByID(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in executable is a POSIX script")
	}
	cwd := resolvePath(t.TempDir())
	link := filepath.Join(t.TempDir(), "cwd-link")
	testenv.Must(t, os.Symlink(cwd, link))
	listHit := opencodeListJSON("ses_saved", cwd)
	for _, tc := range []struct {
		name      string
		cwd       string
		get       opencodeReply
		list      opencodeReply
		wantSaved bool
	}{
		{
			name: "hit with empty project list",
			cwd:  cwd,
			get:  opencodeReply{stdout: opencodeSessionGetJSON("ses_saved", cwd)},
			list: opencodeReply{stdout: `[]`}, wantSaved: true,
		},
		{
			name: "hit through symlinked cwd",
			cwd:  link,
			get:  opencodeReply{stdout: opencodeSessionGetJSON("ses_saved", cwd)},
			list: opencodeReply{stdout: `[]`}, wantSaved: true,
		},
		{
			name: "hit with stderr warning",
			cwd:  cwd,
			get:  opencodeReply{stdout: opencodeSessionGetJSON("ses_saved", cwd), stderr: "warning from wrapper"},
			list: opencodeReply{stdout: `[]`}, wantSaved: true,
		},
		{
			name: "id mismatch",
			cwd:  cwd,
			get:  opencodeReply{stdout: opencodeSessionGetJSON("ses_other", cwd)},
			list: opencodeReply{stdout: listHit},
		},
		{
			name: "directory mismatch",
			cwd:  cwd,
			get:  opencodeReply{stdout: opencodeSessionGetJSON("ses_saved", t.TempDir())},
			list: opencodeReply{stdout: listHit},
		},
		{
			name: "session not found",
			cwd:  cwd,
			get: opencodeReply{
				stdout: `{"_tag":"SessionNotFoundError","sessionID":"ses_saved","message":"Session not found: ses_saved"}`,
				stderr: "HTTP 404 Not Found", exit: 1,
			},
			list: opencodeReply{stdout: listHit},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := opencodeScriptEnv(t, tc.get, tc.list)
			saved, err := Saved("opencode", "opencode", "ses_saved", Launch{Cwd: tc.cwd, Env: env})
			if saved != tc.wantSaved || err != nil {
				t.Fatalf("Saved = %v, %v, want %v, nil", saved, err, tc.wantSaved)
			}
		})
	}
}

func TestSavedOpencodeSessionGetFailures(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in executable is a POSIX script")
	}
	cwd := resolvePath(t.TempDir())
	listHit := opencodeListJSON("ses_saved", cwd)
	for _, tc := range []struct {
		name      string
		get       opencodeReply
		wantError []string
		omit      []string
	}{
		{
			name:      "missing proxy",
			get:       opencodeReply{stderr: "missing proxy environment\n  HTTPS_PROXY is required\n", exit: 2},
			wantError: []string{"exit status 2", "missing proxy environment HTTPS_PROXY is required"},
		},
		{
			name:      "404 without structured tag",
			get:       opencodeReply{stderr: "HTTP 404 Not Found\n", exit: 1},
			wantError: []string{"exit status 1", "HTTP 404 Not Found"},
		},
		{
			name:      "redacted stderr",
			get:       opencodeReply{stderr: "missing proxy token=token-secret password: password-secret https://user:pass@host/", exit: 2},
			wantError: []string{"exit status 2", "missing proxy", "[REDACTED]"},
			omit:      []string{"token-secret", "password-secret", "user:pass"},
		},
		{
			name:      "stderr tail",
			get:       opencodeReply{stderr: "START-OF-OUTPUT" + strings.Repeat("noise ", 200) + "END-OF-OUTPUT\n", exit: 2},
			wantError: []string{"exit status 2", "END-OF-OUTPUT"}, omit: []string{"START-OF-OUTPUT"},
		},
		{
			name:      "stdout fallback",
			get:       opencodeReply{stdout: "missing proxy on stdout", exit: 2},
			wantError: []string{"exit status 2", "missing proxy on stdout"},
		},
		{
			name:      "invalid JSON",
			get:       opencodeReply{stdout: "START-OF-OUTPUT" + strings.Repeat("noise ", 200) + "token=json-secret END-OF-OUTPUT"},
			wantError: []string{"invalid character", "END-OF-OUTPUT", "[REDACTED]"},
			omit:      []string{"START-OF-OUTPUT", "json-secret"},
		},
		{
			name:      "unknown error tag",
			get:       opencodeReply{stdout: `{"_tag":"UnknownError","message":"boom"}`, exit: 1},
			wantError: []string{"exit status 1", "UnknownError"},
		},
		{
			name:      "missing data",
			get:       opencodeReply{stdout: `{}`},
			wantError: []string{"unexpected response"},
		},
		{
			name:      "missing id",
			get:       opencodeReply{stdout: `{"data":{"location":{"directory":` + jsonString(cwd) + `}}}`},
			wantError: []string{"unexpected response"},
		},
		{
			name:      "missing location",
			get:       opencodeReply{stdout: `{"data":{"id":"ses_saved"}}`},
			wantError: []string{"unexpected response"},
		},
		{
			name:      "missing directory",
			get:       opencodeReply{stdout: `{"data":{"id":"ses_saved","location":{}}}`},
			wantError: []string{"unexpected response"},
		},
		{
			name:      "not found tag on success",
			get:       opencodeReply{stdout: `{"_tag":"SessionNotFoundError"}`},
			wantError: []string{"unexpected response"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := opencodeScriptEnv(t, tc.get, opencodeReply{stdout: listHit})
			saved, err := Saved("opencode", "opencode", "ses_saved", Launch{Cwd: cwd, Env: env})
			if saved || err == nil {
				t.Fatalf("Saved = %v, %v, want false and an error", saved, err)
			}
			t.Log(err)
			if !strings.HasPrefix(err.Error(), "cannot read the conversations opencode saved:") {
				t.Errorf("error lost its prefix: %v", err)
			}
			for _, want := range tc.wantError {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error %q does not contain %q", err, want)
				}
			}
			for _, secret := range tc.omit {
				if strings.Contains(err.Error(), secret) {
					t.Errorf("error contains %q", secret)
				}
			}
		})
	}
}

func TestSavedOpencodeSessionGetTimeoutDoesNotFallBack(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in executable is a POSIX script")
	}
	cwd := resolvePath(t.TempDir())
	previous := opencodeSessionGet
	opencodeSessionGet = func(string, Env, string) ([]byte, error) {
		return []byte(`No directory or command named "api"`), context.DeadlineExceeded
	}
	t.Cleanup(func() { opencodeSessionGet = previous })
	env := opencodeScriptEnv(t, opencodeReply{}, opencodeReply{stdout: opencodeListJSON("ses_saved", cwd)})
	saved, err := Saved("opencode", "opencode", "ses_saved", Launch{Cwd: cwd, Env: env})
	if saved || err == nil {
		t.Fatalf("Saved = %v, %v, want false and an error", saved, err)
	}
	if !strings.HasPrefix(err.Error(), "cannot read the conversations opencode saved:") || !strings.Contains(err.Error(), "context deadline exceeded") {
		t.Fatalf("error = %v, want the timed-out query diagnostic with its prefix", err)
	}
}

func TestSavedOpencodeSessionGetUnsupportedFallsBackToList(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in executable is a POSIX script")
	}
	cwd := resolvePath(t.TempDir())
	listHit := opencodeListJSON("ses_saved", cwd)
	for _, tc := range []struct {
		name      string
		get       opencodeReply
		list      opencodeReply
		wantSaved bool
		wantError []string
		omit      []string
	}{
		{
			name:      "operation not found",
			get:       opencodeReply{stderr: "Error: Operation not found: session.get\n", exit: 1},
			list:      opencodeReply{stdout: listHit},
			wantSaved: true,
		},
		{
			name:      "api command missing",
			get:       opencodeReply{stdout: `No directory or command named "api"`, exit: 1},
			list:      opencodeReply{stdout: listHit},
			wantSaved: true,
		},
		{
			name:      "legacy unknown command",
			get:       opencodeReply{stderr: "Error: unknown command 'api'\n", exit: 1},
			list:      opencodeReply{stdout: listHit},
			wantSaved: true,
		},
		{
			name:      "legacy unknown argument",
			get:       opencodeReply{stderr: "Unknown argument: api\n", exit: 1},
			list:      opencodeReply{stdout: listHit},
			wantSaved: true,
		},
		{
			name:      "fallback list misses id",
			get:       opencodeReply{stderr: "Operation not found: session.get", exit: 1},
			list:      opencodeReply{stdout: `[]`},
			wantSaved: false,
		},
		{
			name:      "fallback list fails",
			get:       opencodeReply{stderr: "Operation not found: session.get", exit: 1},
			list:      opencodeReply{stderr: "missing proxy token=list-secret", exit: 2},
			wantError: []string{"exit status 2", "missing proxy", "[REDACTED]"},
			omit:      []string{"list-secret"},
		},
		{
			name:      "other unknown operation does not fall back",
			get:       opencodeReply{stderr: "Operation not found: session.delete", exit: 1},
			list:      opencodeReply{stdout: listHit},
			wantError: []string{"exit status 1", "session.delete"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := opencodeScriptEnv(t, tc.get, tc.list)
			saved, err := Saved("opencode", "opencode", "ses_saved", Launch{Cwd: cwd, Env: env})
			if len(tc.wantError) == 0 {
				if saved != tc.wantSaved || err != nil {
					t.Fatalf("Saved = %v, %v, want %v, nil", saved, err, tc.wantSaved)
				}
				return
			}
			if saved || err == nil {
				t.Fatalf("Saved = %v, %v, want false and an error", saved, err)
			}
			if !strings.HasPrefix(err.Error(), "cannot read the conversations opencode saved:") {
				t.Errorf("error lost its prefix: %v", err)
			}
			for _, want := range tc.wantError {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error %q does not contain %q", err, want)
				}
			}
			for _, secret := range tc.omit {
				if strings.Contains(err.Error(), secret) {
					t.Errorf("error contains %q", secret)
				}
			}
		})
	}
}

func TestSavedKiroSessionList(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in executable is a POSIX script")
	}
	cwd := resolvePath(t.TempDir())
	list := func(dir string) string {
		return `[{"cwd":` + jsonString(dir) + `,"sessions":[{"sessionId":"sess_saved","updatedAt":"2026-11-06T15:41:55.078Z"}],"complete":true}]`
	}
	for _, tc := range []struct {
		name, stdout, stderr string
		exit                 int
		wantSaved            bool
		wantError            []string
		omit                 []string
	}{
		{
			name: "missing proxy", exit: 2,
			stderr:    "missing proxy environment\n  HTTPS_PROXY is required\n",
			wantError: []string{"kiro-cli chat --list-sessions", "exit status 2", "missing proxy environment HTTPS_PROXY is required"},
		},
		{
			name: "redacted stderr", exit: 2,
			stderr:    "missing proxy token=token-secret password: password-secret https://user:pass@host/",
			wantError: []string{"exit status 2", "missing proxy", "[REDACTED]"},
			omit:      []string{"token-secret", "password-secret", "user:pass"},
		},
		{
			name: "stderr tail", exit: 2,
			stderr:    "START-OF-OUTPUT" + strings.Repeat("noise ", 200) + "END-OF-OUTPUT\n",
			wantError: []string{"exit status 2", "END-OF-OUTPUT"}, omit: []string{"START-OF-OUTPUT"},
		},
		{
			name: "stdout fallback", exit: 2, stdout: "missing proxy on stdout",
			wantError: []string{"exit status 2", "missing proxy on stdout"},
		},
		{
			name:      "invalid JSON",
			stdout:    "START-OF-OUTPUT" + strings.Repeat("noise ", 200) + "token=json-secret END-OF-OUTPUT",
			wantError: []string{"kiro-cli chat --list-sessions: printed no session list", "END-OF-OUTPUT", "[REDACTED]"},
			omit:      []string{"START-OF-OUTPUT", "json-secret"},
		},
		{name: "saved with stderr warning", stderr: "warning from wrapper", stdout: list(cwd), wantSaved: true},
		{name: "missing id", stdout: strings.ReplaceAll(list(cwd), "sess_saved", "sess_other")},
		{name: "other directory", stdout: list(t.TempDir())},
		{name: "empty list", stdout: `[]`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bin := t.TempDir()
			quote := func(value string) string { return "'" + strings.ReplaceAll(value, "'", "'\"'\"'") + "'" }
			script := fmt.Sprintf("#!/bin/sh\n[ \"$*\" = 'chat --list-sessions -f json' ] || exit 99\nprintf '%%s\\n' %s\nprintf '%%s\\n' %s >&2\nexit %d\n", quote(tc.stdout), quote(tc.stderr), tc.exit)
			testenv.Must(t, os.WriteFile(filepath.Join(bin, "kiro-cli"), []byte(script), 0o755))
			saved, err := Saved("kiro", "kiro", "sess_saved", Launch{Cwd: cwd, Env: Env{"PATH": bin}})
			if len(tc.wantError) == 0 {
				if saved != tc.wantSaved || err != nil {
					t.Fatalf("Saved = %v, %v, want %v, nil", saved, err, tc.wantSaved)
				}
				return
			}
			if saved || err == nil {
				t.Fatalf("Saved = %v, %v, want false and an error", saved, err)
			}
			if !strings.HasPrefix(err.Error(), "cannot read the conversations kiro saved:") {
				t.Errorf("error lost its prefix: %v", err)
			}
			for _, want := range tc.wantError {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error %q does not contain %q", err, want)
				}
			}
			for _, secret := range tc.omit {
				if strings.Contains(err.Error(), secret) {
					t.Errorf("error contains %q", secret)
				}
			}
		})
	}
}

func TestSavedOtherStoreKeepsGenericError(t *testing.T) {
	_, err := Saved("codex", "codex", "ses_saved", Launch{Cwd: t.TempDir(), Env: Env{"CODEX_HOME": t.TempDir()}})
	if err == nil || err.Error() != "cannot read the conversations codex saved" {
		t.Fatalf("Saved error = %v, want the generic store error", err)
	}
}

func TestOpencodeListErrorRedactsTail(t *testing.T) {
	for _, tc := range []struct {
		name, output string
		secrets      []string
	}{
		{"URL userinfo", "proxy https://alice:proxy-pass@host/ missing proxy", []string{"alice", "proxy-pass"}},
		{"URL apostrophe", "proxy https://alice:pa'ss@host/ missing proxy", []string{"alice", "pa'ss"}},
		{"URL field boundary", `{"url":"https://host","password":"prefix@tail-secret","error":"missing proxy"}`, []string{"prefix", "tail-secret"}},
		{"serialized URL field boundary", jsonString(`{"url":"https://host","password":"prefix@tail-secret","error":"missing proxy"}`), []string{"prefix", "tail-secret"}},
		{"bearer", "Authorization: Bearer bearer-value\nmissing proxy", []string{"bearer-value"}},
		{"proxy authorization", "Proxy-Authorization: Basic encoded-credentials\nmissing proxy", []string{"encoded-credentials"}},
		{"other authorization scheme", "Authorization: Token credential-value\nmissing proxy", []string{"credential-value"}},
		{"quoted bearer", `Bearer "quoted-auth" missing proxy`, []string{"quoted-auth"}},
		{"bearer after quoted header", `Authorization: "Bearer first second" Bearer standalone-secret missing proxy`, []string{"first", "second", "standalone-secret"}},
		{"basic after quoted header", `Authorization: "Basic first second" Basic standalone-secret missing proxy`, []string{"first", "second", "standalone-secret"}},
		{"bearer crossing quoted header", `Authorization: "Bearer first" Bearer standalone-secret missing proxy`, []string{"first", "standalone-secret"}},
		{"basic crossing quoted header", `Authorization: "Basic first" Basic standalone-secret missing proxy`, []string{"first", "standalone-secret"}},
		{"serialized bearer", `Bearer \"serialized-auth\" missing proxy`, []string{"serialized-auth"}},
		{"serialized", `{"error":"config: {\"apiKey\":\"nested-secret\"} missing proxy"}`, []string{"nested-secret"}},
		{"serialized token-like key", jsonString(`{"GHP_TOKEN":"private-value","error":"missing proxy"}`), []string{"private-value"}},
		{"serialized URL", `{"error":"proxy https:\/\/alice:proxy-pass@host/ missing proxy"}`, []string{"alice", "proxy-pass"}},
		{"serialized quoted value", jsonString(`config: {"apiKey":"prefix\" suffix"} missing proxy`), []string{"prefix", "suffix"}},
		{"nested serialization", jsonString(jsonString(`config: {"apiKey":"prefix\" suffix"} missing proxy`)), []string{"prefix", "suffix"}},
		{"environment", "ACCESS_TOKEN=access-value API_KEY=key-value PASSWORD=password-value PROXY_AUTH=proxy-value missing proxy", []string{"access-value", "key-value", "password-value", "proxy-value"}},
		{"keys", "PRIVATE_KEY=private-value access_key: access-value KEY=bare-value missing proxy", []string{"private-value", "access-value", "bare-value"}},
		{"escaped pair value", `password=\"first second\" missing proxy`, []string{"first", "second"}},
		{"escaped adjacent pair value", `PASSWORD=prefix\"first second\" missing proxy`, []string{"prefix", "first", "second"}},
		{"serialized adjacent pair value", jsonString(`PASSWORD=prefix"first second" missing proxy`), []string{"prefix", "first", "second"}},
		{"nested serialized adjacent pair value", jsonString(jsonString(`PASSWORD=prefix"first second" missing proxy`)), []string{"prefix", "first", "second"}},
		{"escaped adjacent flag value", `--password prefix\"first second\" missing proxy`, []string{"prefix", "first", "second"}},
		{"escaped flag value", `--password \"first second\" missing proxy`, []string{"first", "second"}},
		{"leading backslash", `password=\slash-secret missing proxy`, []string{"slash-secret"}},
		{"unfinished quoted value", `missing proxy password="unfinished secret`, []string{"unfinished"}},
		{"unfinished bearer", `missing proxy Bearer "unfinished secret`, []string{"unfinished"}},
		{"escaped single quoted flag", `--password \'first second\' missing proxy`, []string{"first", "second"}},
		{"flags", "--password flag-password --api-key flag-key --token flag-token --secret flag-secret missing proxy", []string{"flag-password", "flag-key", "flag-token", "flag-secret"}},
		{"adjacent shell fragments", `PASSWORD=fst"middle words"end missing proxy`, []string{"fst", "middle", "words", "end"}},
		{"adjacent quoted fragments", `PASSWORD="one""two" missing proxy`, []string{"one", "two"}},
		{"flag shell fragments", `--password "one"two\ three missing proxy`, []string{"one", "two", "three"}},
		{"escaped shell spaces", `API_KEY=first\ second\ third missing proxy`, []string{"first", "second", "third"}},
		{"credential aliases", "DB_PASS=db-value auth=auth-value cookie=cookie-value session=session-value missing proxy", []string{"db-value", "auth-value", "cookie-value", "session-value"}},
		{"cookie header", "Cookie: session=cookie-one; other=cookie-two\nmissing proxy", []string{"cookie-one", "cookie-two"}},
		{"bare tokens", "sk-bare-secret ghp_bare-secret github_pat_bare-secret xoxb-bare-secret AKIAbaresecret missing proxy", []string{"sk-bare-secret", "ghp_bare-secret", "github_pat_bare-secret", "xoxb-bare-secret", "AKIAbaresecret"}},
		{"pairs", "token: token-value api-key: api-value proxy-auth: auth-value client_secret=secret-value missing proxy", []string{"token-value", "api-value", "auth-value", "secret-value"}},
		{"punctuation", "password=one,two&three;four missing proxy", []string{"one", "two", "three", "four"}},
		{"quoted", `{"token": "quoted token", "password": "escaped\" password"} password='quoted password' missing proxy`, []string{"quoted token", "escaped", "quoted password"}},
		{"query", "https://host/?token=query-value&api_key=query-key missing proxy", []string{"query-value", "query-key"}},
		{"long secret", "START token=" + strings.Repeat("secret-value", 100) + " missing proxy", []string{"secret-value"}},
		{"long log", "START " + strings.Repeat("noise ", 100) + "token=tail-secret missing proxy", []string{"START", "tail-secret"}},
		{"unicode", strings.Repeat("界", 200) + " missing proxy", nil},
		{"controls", "\r\nmissing\tproxy\x00", nil},
		{"styled key", "\x1b[31mPASSWORD\x1b[0m=styled-secret missing proxy", []string{"styled-secret"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			message := opencodeListError(errors.New("list failed"), []byte(tc.output)).Error()
			if !strings.HasPrefix(message, "list failed: ") || !strings.Contains(message, "missing proxy") {
				t.Fatalf("lost non-secret diagnostic: %q", message)
			}
			for _, secret := range tc.secrets {
				if strings.Contains(message, secret) {
					t.Errorf("diagnostic contains %q", secret)
				}
			}
			if len(message) > len("list failed: ")+384+3 || !utf8.ValidString(message) || strings.ContainsAny(message, "\r\n\t\x1b\x00") {
				t.Errorf("diagnostic is not bounded, single-line UTF-8: %q", message)
			}
		})
	}
}

func TestOpencodeListErrorQuotedHeadersKeepDiagnostic(t *testing.T) {
	for _, header := range []string{"cookie", "authorization"} {
		for _, value := range []string{"Bearer private-value", "session=private-value"} {
			output := fmt.Sprintf(`{"%s":"%s","error":"missing proxy environment"}`, header, value)
			for _, serialized := range []string{output, jsonString(output), jsonString(jsonString(output))} {
				message := opencodeListError(errors.New("list failed"), []byte(serialized)).Error()
				if !strings.Contains(message, "missing proxy environment") || !strings.Contains(message, "[REDACTED]") || strings.Contains(message, "private-value") {
					t.Errorf("quoted %s diagnostic = %q", header, message)
				}
			}
		}
	}
}

func TestOpencodeListErrorManyQuotedHeaders(t *testing.T) {
	output := strings.Repeat("{\"Authorization\":\"Bearer private-value\"}\n{\"cookie\":\"session=private-value\"}\n", 500)
	message := opencodeListError(errors.New(output), nil).Error()
	want := strings.TrimSpace(strings.Repeat(`{"Authorization":"[REDACTED]"} {"cookie":"[REDACTED]"} `, 500))
	if message != want {
		t.Fatal("quoted headers lost their boundaries or retained a secret")
	}
}

func BenchmarkOpencodeListErrorQuotedHeaders(b *testing.B) {
	for _, lines := range []int{1000, 2000} {
		b.Run(fmt.Sprint(lines), func(b *testing.B) {
			output := []byte(strings.Repeat("{\"Authorization\":\"Bearer private-value\"}\n{\"cookie\":\"session=private-value\"}\n", lines/2))
			err := errors.New("list failed")
			b.ResetTimer()
			for b.Loop() {
				opencodeListError(err, output)
			}
		})
	}
}

func TestOpencodeListErrorOtherFailures(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want string
	}{
		{&exec.Error{Name: "opencode", Err: exec.ErrNotFound}, "opencode"},
		{context.DeadlineExceeded, "context deadline exceeded"},
		{errors.New("cannot start wrapper"), "cannot start wrapper"},
		{errors.New("cannot start token=error-secret"), "cannot start token=[REDACTED]"},
	} {
		message := opencodeListError(tc.err, nil).Error()
		if !strings.Contains(message, tc.want) || strings.Contains(message, "exit status") || strings.Contains(message, "error-secret") {
			t.Errorf("diagnostic = %q, want %q without an invented exit status or secret", message, tc.want)
		}
	}
}

func TestOpencodeListErrorOverlappingSecrets(t *testing.T) {
	for _, output := range []string{
		`password="Bearer " Bearer standalone-secret missing proxy`,
		`password=bearer standalone-secret missing proxy`,
	} {
		message := opencodeListError(errors.New("list failed"), []byte(output)).Error()
		if strings.Contains(message, "standalone-secret") || !strings.HasPrefix(message, "list failed: ") {
			t.Fatalf("overlapping diagnostic = %q", message)
		}
	}
}

func TestOpencodeListErrorExitStatus(t *testing.T) {
	if os.Getenv("AM_TEST_OPENCODE_DIAGNOSTIC") == "truncated" {
		start, end := "boundary-secret PASSWORD=", " missing proxy"
		suffix := start + strings.Repeat("x", 32768-len(start)-len(end)) + end
		fmt.Fprint(os.Stderr, strings.Repeat("noise\n", 7000)+"TOKEN="+suffix)
		os.Exit(2)
	}
	if os.Getenv("AM_TEST_OPENCODE_DIAGNOSTIC") == "exit" {
		fmt.Fprintln(os.Stdout, "stdout fallback")
		fmt.Fprintln(os.Stderr, "missing proxy token=stderr-secret")
		os.Exit(2)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestOpencodeListErrorExitStatus$")
	cmd.Env = append(os.Environ(), "AM_TEST_OPENCODE_DIAGNOSTIC=exit")
	stdout, err := cmd.Output()
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) || exitErr.ExitCode() != 2 {
		t.Fatalf("helper error = %v, want exit code 2", err)
	}
	message := opencodeListError(fmt.Errorf("session list: %w", err), stdout).Error()
	if message != "session list: exit status 2: missing proxy token=[REDACTED]" {
		t.Fatalf("diagnostic = %q", message)
	}
	exitErr.Stderr = []byte(" \n")
	if message := opencodeListError(err, stdout).Error(); message != "exit status 2: stdout fallback" {
		t.Fatalf("stdout fallback diagnostic = %q", message)
	}
	cmd = exec.Command(os.Args[0], "-test.run=^TestOpencodeListErrorExitStatus$")
	cmd.Env = append(os.Environ(), "AM_TEST_OPENCODE_DIAGNOSTIC=truncated")
	stdout, err = cmd.Output()
	if !errors.As(err, &exitErr) || exitErr.ExitCode() != 2 {
		t.Fatalf("truncated helper error = %v, want exit code 2", err)
	}
	if message := opencodeListError(err, stdout).Error(); message != "exit status 2: [stderr omitted after truncation]" {
		t.Fatalf("truncated stderr diagnostic = %q", message)
	}
}
