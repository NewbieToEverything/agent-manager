// Package agentsession reads back the conversation id an agent CLI minted
// for a session the manager launched, for tools that do not accept a
// chosen id at launch (codex, opencode, gemini, hermes, command-code, muse,
// antigravity, omp, cursor, kiro).
// Revive resumes that exact id instead of the working directory's most recent
// conversation, which is the wrong one whenever sessions share a directory.
package agentsession

import (
	"bufio"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"
	_ "modernc.org/sqlite"
)

// clockSlack absorbs small differences between the manager's launch clock
// and the filesystem timestamp on the store entry the CLI writes.
const clockSlack = 10 * time.Second

// opencodeScanLimit caps how many of the most-recent sessions we inspect per
// capture. `opencode session list` is newest-first, so a just-launched
// session sits near the top; scanning further only spends process spawns.
const opencodeScanLimit = 40

// opencodeCLITimeout bounds each opencode subprocess so a hung CLI cannot
// stall the poll loop.
const opencodeCLITimeout = 15 * time.Second

var hermesProfilePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

// resolvePath canonicalizes a directory so a session launched via a
// symlinked path (macOS /tmp -> /private/tmp) still matches the store
// entry, which records the resolved path. Unresolvable paths compare raw.
func resolvePath(p string) string {
	if resolved, err := filepath.EvalSymlinks(p); err == nil {
		return resolved
	}
	return p
}

// Capture returns the conversation id a tool wrote for a session launched
// in cwd at or after launchedAt. sessionStore selects the on-disk format
// ("codex", "opencode", "gemini", "hermes", "command-code", "muse",
// "antigravity", "omp", "cursor" or "kiro"). claimed holds ids already bound to other sessions,
// so two sessions started in one directory do not capture the same
// conversation. terminal is the tty device of the session's pane: omp
// records which session each terminal runs, which tells sessions sharing a
// directory apart where file times cannot; the other stores ignore it. It
// returns ok=false when no confident match exists yet; the caller retries on
// the next poll.
func Capture(sessionStore, cwd string, launchedAt time.Time, claimed map[string]bool, terminal string) (string, bool) {
	switch sessionStore {
	case "codex":
		return captureCodex(codexRoot(managerEnv), cwd, launchedAt, claimed)
	case "opencode":
		return captureOpencode(cwd, launchedAt, claimed)
	case "gemini":
		return captureGemini(geminiRoot(managerEnv), cwd, launchedAt, claimed)
	case "hermes":
		return captureHermes(hermesStateDB(managerEnv, ""), cwd, launchedAt, claimed)
	case "command-code":
		return captureCommandCode(commandCodeRoot(managerEnv), cwd, launchedAt, claimed)
	case "muse":
		return captureMuse(museRoot(managerEnv), cwd, launchedAt, claimed)
	case "antigravity":
		return captureAntigravity(antigravityRoot(managerEnv), cwd, launchedAt, claimed)
	case "omp":
		return captureOmp(ompRoot(managerEnv), cwd, terminal, launchedAt, claimed)
	case "cursor":
		return captureCursor(cursorConfigDir(managerEnv), cwd, launchedAt, claimed)
	case "kiro":
		return captureKiro(cwd, launchedAt, claimed)
	default:
		return "", false
	}
}

// Snapshot records every conversation the store currently holds for cwd
// with its last activity time, taken just before a relaunch pane starts.
// Recapture then admits only conversations whose activity outruns what this
// saw, which tells the conversation the picker selected apart from ones that
// merely predate the launch. ok=false when the store cannot be read; the
// relaunch proceeds without a snapshot and recapture refuses to guess.
func Snapshot(sessionStore, cwd string) (map[string]int64, bool) {
	return snapshotUnder(sessionStore, cwd, "", managerEnv)
}

func snapshotUnder(sessionStore, cwd, profile string, env Env) (map[string]int64, bool) {
	switch sessionStore {
	case "codex":
		return snapshotCodex(codexRoot(env), cwd)
	case "opencode", "kiro":
		snapshot, err := snapshotListed(sessionStore, cwd, env)
		return snapshot, err == nil
	case "gemini":
		return snapshotGemini(geminiRoot(env), cwd)
	case "hermes":
		return snapshotHermes(hermesStateDB(env, profile), cwd)
	case "command-code":
		return snapshotCommandCode(commandCodeRoot(env), cwd)
	case "muse":
		return snapshotMuse(museRoot(env), cwd)
	case "antigravity":
		return snapshotAntigravity(antigravityRoot(env), cwd)
	case "omp":
		return snapshotOmp(ompRoot(env), cwd)
	case "cursor":
		return snapshotCursor(cursorConfigDir(env), cwd)
	default:
		return nil, false
	}
}

// Recapture returns the conversation a resumed session picked, admitting
// only conversations whose activity outruns the pre-launch snapshot: picking
// an existing conversation shows as activity after the snapshot, where a
// plain launch cutoff would also admit conversations merely predating the
// launch. A nil snapshot or several qualifying conversations refuses rather
// than guess. hermes carries no file mtime to touch, so its signal is the
// activity columns in state.db.
func Recapture(sessionStore, cwd string, snapshot map[string]int64, claimed map[string]bool) (string, bool) {
	if snapshot == nil {
		return "", false
	}
	var cands []candidate
	switch sessionStore {
	case "codex":
		cands = recaptureCodex(codexRoot(managerEnv), cwd, snapshot, claimed)
	case "gemini":
		cands = recaptureGemini(geminiRoot(managerEnv), cwd, snapshot, claimed)
	case "command-code":
		cands = recaptureCommandCode(commandCodeRoot(managerEnv), cwd, snapshot, claimed)
	case "opencode":
		cands = recaptureOpencode(cwd, snapshot, claimed)
	case "hermes":
		return recaptureHermes(hermesStateDB(managerEnv, ""), cwd, snapshot, claimed)
	case "muse":
		cands = recaptureMuse(museRoot(managerEnv), cwd, snapshot, claimed)
	case "antigravity":
		cands = recaptureAntigravity(antigravityRoot(managerEnv), cwd, snapshot, claimed)
	case "omp":
		cands = recaptureOmp(ompRoot(managerEnv), cwd, snapshot, claimed)
	case "cursor":
		cands = recaptureCursor(cursorConfigDir(managerEnv), cwd, snapshot, claimed)
	case "kiro":
		cands = recaptureKiro(cwd, snapshot, claimed)
	default:
		return "", false
	}
	if len(cands) != 1 {
		return "", false
	}
	return cands[0].id, true
}

// Forks lists every fork the store records of sourceID, taken just before a
// fork is made inside the running source (fork_keys). ForkedFrom then skips
// these: a fork still in use keeps writing its log, so no timestamp tells it
// apart from the new one. ok=false when the store cannot be read.
func Forks(sessionStore, sourceID string) (map[string]bool, bool) {
	switch sessionStore {
	case "muse":
		forks, err := museForks(museRoot(managerEnv), sourceID, time.Time{})
		if err != nil {
			return nil, false
		}
		known := make(map[string]bool, len(forks))
		for _, id := range forks {
			known[id] = true
		}
		return known, true
	default:
		return nil, false
	}
}

// ForkedFrom returns the fork of sourceID written at or after since that the
// earlier Forks listing did not hold.
func ForkedFrom(sessionStore, sourceID string, since time.Time, earlier map[string]bool) (string, bool) {
	switch sessionStore {
	case "muse":
		forks, err := museForks(museRoot(managerEnv), sourceID, since.Add(-clockSlack))
		if err != nil {
			return "", false
		}
		for _, id := range forks {
			if !earlier[id] {
				return id, true
			}
		}
		return "", false
	default:
		return "", false
	}
}

// afterSnapshot reports whether the conversation's activity postdates what
// the pre-launch snapshot recorded: a conversation the snapshot never saw
// was minted since, and a seen one must have moved since it was recorded.
func afterSnapshot(snapshot map[string]int64, id string, activity int64) bool {
	prev, seen := snapshot[id]
	return !seen || activity > prev
}

func snapshotCandidates(cands []candidate, err error) (map[string]int64, bool) {
	if err != nil {
		return nil, false
	}
	snapshot := make(map[string]int64, len(cands))
	for _, cand := range cands {
		snapshot[cand.id] = cand.modTime.UnixNano()
	}
	return snapshot, true
}

func captureCandidates(cands []candidate, err error) (string, bool) {
	if err != nil {
		return "", false
	}
	return pickEarliest(cands)
}

func recaptureCandidates(cands []candidate, err error, snapshot map[string]int64) []candidate {
	if err != nil {
		return nil
	}
	matched := cands[:0]
	for _, cand := range cands {
		if afterSnapshot(snapshot, cand.id, cand.modTime.UnixNano()) {
			matched = append(matched, cand)
		}
	}
	return matched
}

func snapshotCodex(root, cwd string) (map[string]int64, bool) {
	return snapshotCandidates(codexCandidates(root, cwd, time.Time{}, nil))
}

func recaptureCodex(root, cwd string, snapshot map[string]int64, claimed map[string]bool) []candidate {
	cands, err := codexCandidates(root, cwd, time.Time{}, claimed)
	return recaptureCandidates(cands, err, snapshot)
}

func snapshotCommandCode(root, cwd string) (map[string]int64, bool) {
	return snapshotCandidates(commandCodeCandidates(root, cwd, time.Time{}, nil))
}

func recaptureCommandCode(root, cwd string, snapshot map[string]int64, claimed map[string]bool) []candidate {
	cands, err := commandCodeCandidates(root, cwd, time.Time{}, claimed)
	return recaptureCandidates(cands, err, snapshot)
}

// snapshotListed snapshots a tool that lists its conversations through its
// own CLI, keeping the error that explains a failed list.
func snapshotListed(sessionStore, cwd string, env Env) (map[string]int64, error) {
	if sessionStore == "kiro" {
		return snapshotKiro(cwd, env)
	}
	return snapshotOpencode(cwd, env)
}

func snapshotOpencode(cwd string, env Env) (map[string]int64, error) {
	entries, err := opencodeSessionListJSON(cwd, env)
	if err != nil {
		return nil, err
	}
	wantCwd := resolvePath(cwd)
	snapshot := map[string]int64{}
	for _, e := range entries {
		if e.ID == "" || resolvePath(e.Directory) != wantCwd {
			continue
		}
		snapshot[e.ID] = e.Updated * int64(time.Millisecond)
	}
	return snapshot, nil
}

// recaptureOpencode is the snapshot's counterpart: the same one-subprocess
// list, admitting the conversation whose update time outran the snapshot.
func recaptureOpencode(cwd string, snapshot map[string]int64, claimed map[string]bool) []candidate {
	entries, err := opencodeSessionListJSON(cwd, managerEnv)
	if err != nil {
		return nil
	}
	wantCwd := resolvePath(cwd)
	var cands []candidate
	for _, e := range entries {
		if e.ID == "" || claimed[e.ID] || resolvePath(e.Directory) != wantCwd {
			continue
		}
		updated := e.Updated * int64(time.Millisecond)
		if !afterSnapshot(snapshot, e.ID, updated) {
			continue
		}
		cands = append(cands, candidate{id: e.ID, modTime: time.Unix(0, updated)})
	}
	return cands
}

// openReadOnly opens a tool's SQLite store read-only, so the manager's
// reads never contend with the tool's own writers.
func openReadOnly(path string) (*sql.DB, error) {
	if path == "" {
		return nil, fmt.Errorf("no database path")
	}
	if _, err := os.Stat(path); err != nil {
		return nil, err
	}
	// A Windows path (C:/...) needs a leading slash, or SQLite reads the drive
	// as the URI authority (file://C:/...) and refuses to open it.
	dbPath := filepath.ToSlash(path)
	if filepath.VolumeName(path) != "" && !strings.HasPrefix(dbPath, "/") {
		dbPath = "/" + dbPath
	}
	dsn := url.URL{Scheme: "file", Path: dbPath}
	query := dsn.Query()
	query.Set("mode", "ro")
	dsn.RawQuery = query.Encode()
	db, err := sql.Open("sqlite", dsn.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	return db, nil
}

// hermesActivitySQL is the freshest activity hermes itself computes: the
// mid-turn heartbeat and the newest message timestamp, either lagging the
// other, floored by the session start. A resumed conversation's first turn
// pushes one of the first two.
const hermesActivitySQL = `MAX(
	COALESCE(s.last_activity_at, s.started_at),
	COALESCE((SELECT MAX(m.timestamp) FROM messages m WHERE m.session_id = s.id), s.started_at),
	s.started_at
)`

func queryHermesActivity(ctx context.Context, db *sql.DB, add func(id string, sessionCwd sql.NullString, activity float64)) error {
	rows, err := db.QueryContext(ctx, `
		SELECT s.id, s.cwd, `+hermesActivitySQL+`
		FROM sessions s
		WHERE s.source = 'cli'`)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id string
		var sessionCwd sql.NullString
		var activity float64
		if err := rows.Scan(&id, &sessionCwd, &activity); err != nil {
			return err
		}
		add(id, sessionCwd, activity)
	}
	return rows.Err()
}

func snapshotHermes(path, cwd string) (map[string]int64, bool) {
	db, err := openReadOnly(path)
	if err != nil {
		return nil, false
	}
	defer func() { _ = db.Close() }()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	wantCwd := resolvePath(cwd)
	snapshot := map[string]int64{}
	err = queryHermesActivity(ctx, db, func(id string, sessionCwd sql.NullString, activity float64) {
		if !sessionIDPattern.MatchString(id) || !sessionCwd.Valid || resolvePath(sessionCwd.String) != wantCwd {
			return
		}
		snapshot[id] = int64(activity * float64(time.Second))
	})
	if err != nil {
		return nil, false
	}
	return snapshot, true
}

// recaptureHermes admits the cwd's conversations whose activity columns
// outran the snapshot: the resumed session is the one that turned again.
func recaptureHermes(path, cwd string, snapshot map[string]int64, claimed map[string]bool) (string, bool) {
	db, err := openReadOnly(path)
	if err != nil {
		return "", false
	}
	defer func() { _ = db.Close() }()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	wantCwd := resolvePath(cwd)
	var cands []candidate
	err = queryHermesActivity(ctx, db, func(id string, sessionCwd sql.NullString, activity float64) {
		if !sessionIDPattern.MatchString(id) || claimed[id] || !sessionCwd.Valid || resolvePath(sessionCwd.String) != wantCwd {
			return
		}
		activityNs := int64(activity * float64(time.Second))
		if !afterSnapshot(snapshot, id, activityNs) {
			return
		}
		cands = append(cands, candidate{id: id, modTime: time.Unix(0, activityNs)})
	})
	if err != nil || len(cands) != 1 {
		return "", false
	}
	return cands[0].id, true
}

func commandCodeRoot(env Env) string {
	home, err := env.homeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".commandcode", "projects")
}

// captureCommandCode finds the conversation Command Code minted for a session
// launched in cwd. Each transcript's first line is a session record carrying
// the id and the working directory, so capture walks the per-project folders
// instead of guessing cmd's project folder naming.
func captureCommandCode(root, cwd string, launchedAt time.Time, claimed map[string]bool) (string, bool) {
	return captureCandidates(commandCodeCandidates(root, cwd, launchedAt.Add(-clockSlack), claimed))
}

func commandCodeCandidates(root, cwd string, cutoff time.Time, claimed map[string]bool) ([]candidate, error) {
	if root == "" {
		return nil, os.ErrNotExist
	}
	wantCwd := resolvePath(cwd)
	var cands []candidate
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		name := d.Name()
		if !strings.HasSuffix(name, ".jsonl") || strings.Contains(name, ".checkpoints.") {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if info.ModTime().Before(cutoff) {
			return nil
		}
		id, sessionCwd, err := commandCodeMeta(path)
		if err != nil {
			return err
		}
		if id == "" || resolvePath(sessionCwd) != wantCwd || claimed[id] {
			return nil
		}
		cands = append(cands, candidate{id: id, modTime: info.ModTime()})
		return nil
	})
	return cands, err
}

func commandCodeMeta(path string) (id, cwd string, err error) {
	first, err := firstLine(path)
	if err != nil {
		return "", "", err
	}
	var line struct {
		Type      string `json:"type"`
		ID        string `json:"id"`
		SessionID string `json:"sessionId"`
		Cwd       string `json:"cwd"`
	}
	if json.Unmarshal(first, &line) != nil || line.Type != "session" {
		return "", "", nil
	}
	// A forked transcript keeps the parent's id in "id" and mints its own in
	// "sessionId" (cmd 1.32.2); prefer it so a fork is never mistaken for its
	// parent, whose id is already claimed.
	if sessionIDPattern.MatchString(line.SessionID) {
		return line.SessionID, line.Cwd, nil
	}
	if !sessionIDPattern.MatchString(line.ID) {
		return "", "", nil
	}
	return line.ID, line.Cwd, nil
}

func hermesStateDB(env Env, profile string) string {
	root := strings.TrimSpace(env.get("HERMES_HOME"))
	if root != "" && filepath.Base(filepath.Dir(root)) == "profiles" {
		if profile == "" {
			return filepath.Join(root, "state.db")
		}
		root = filepath.Dir(filepath.Dir(root))
	}
	if root == "" {
		home, err := hermesDefaultHome(env)
		if err != nil {
			return ""
		}
		root = home
	}
	if profile == "" {
		if data, err := os.ReadFile(filepath.Join(root, "active_profile")); err == nil {
			profile = strings.TrimSpace(string(data))
		}
	}
	if profile != "" && profile != "default" && hermesProfilePattern.MatchString(profile) {
		return filepath.Join(root, "profiles", profile, "state.db")
	}
	return filepath.Join(root, "state.db")
}

// captureHermes finds the CLI conversation Hermes created after first input.
// Hermes records exact cwd and Unix creation time in state.db, which
// distinguishes parallel sessions in the same project.
func captureHermes(path, cwd string, launchedAt time.Time, claimed map[string]bool) (string, bool) {
	db, err := openReadOnly(path)
	if err != nil {
		return "", false
	}
	defer db.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	rows, err := db.QueryContext(ctx, `
		SELECT id, cwd, started_at
		FROM sessions
		WHERE source = 'cli' AND started_at >= ?
		ORDER BY started_at ASC
		LIMIT 200`, float64(launchedAt.UnixNano())/float64(time.Second))
	if err != nil {
		return "", false
	}
	defer rows.Close()
	wantCwd := resolvePath(cwd)
	var cands []candidate
	for rows.Next() {
		var id string
		var sessionCwd sql.NullString
		var started float64
		if rows.Scan(&id, &sessionCwd, &started) != nil {
			return "", false
		}
		if !sessionIDPattern.MatchString(id) || claimed[id] || !sessionCwd.Valid || resolvePath(sessionCwd.String) != wantCwd {
			continue
		}
		cands = append(cands, candidate{id: id, modTime: time.Unix(0, int64(started*float64(time.Second)))})
	}
	if rows.Err() != nil {
		return "", false
	}
	return pickEarliest(cands)
}

func codexRoot(env Env) string {
	if home := env.get("CODEX_HOME"); home != "" {
		return filepath.Join(home, "sessions")
	}
	home, err := env.homeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".codex", "sessions")
}

// runOpencode runs an opencode subcommand from cwd and returns its stdout.
// Reading ids and metadata from opencode's own CLI keeps capture working
// when opencode changes its private on-disk storage layout between releases,
// which a hardcoded store path does not survive. The command runs in cwd
// because `opencode session list` is scoped to the calling directory's
// project, so a session's own conversations only surface from its cwd.
func runOpencode(cwd string, env Env, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), opencodeCLITimeout)
	defer cancel()
	cmd := env.command(ctx, "opencode", args...)
	cmd.Dir = cwd
	return cmd.Output()
}

// sessionIDPattern is the shape a conversation id has in every store we
// read: a UUID from codex, gemini and hermes, and opencode's ses_ token.
// The id arrives from a file or database the agent CLI owns rather than
// from us, and it goes on to name a session and reach a command line, so
// one shaped like anything else is left where it was found.
var sessionIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)

// ValidSessionID reports whether an id an agent reported has the shape a
// conversation id is allowed to take before it reaches a command line.
func ValidSessionID(id string) bool {
	return sessionIDPattern.MatchString(id)
}

// opencodeListEntry is one row of `opencode session list --format json`,
// newest first, which carries every field capture, snapshot and recapture
// read in one subprocess. The rows are the same from OpenCode 1.0 through
// 2.x, where `export` moved under `session` and its info block changed
// shape. Created and Updated are Unix timestamps in milliseconds, verified
// against the real CLI.
type opencodeListEntry struct {
	ID        string `json:"id"`
	Directory string `json:"directory"`
	Created   int64  `json:"created"`
	Updated   int64  `json:"updated"`
}

// A package variable so tests substitute canned output.
var opencodeSessionListJSON = func(cwd string, env Env) ([]opencodeListEntry, error) {
	out, err := runOpencode(cwd, env, "session", "list", "--format", "json", "--standalone")
	if err != nil {
		return nil, opencodeListError(err, out)
	}
	var entries []opencodeListEntry
	if err := json.Unmarshal(out, &entries); err != nil {
		return nil, opencodeListError(err, out)
	}
	return entries, nil
}

const opencodeRedactionInputBytes = 128 << 10

const opencodeSecretKey = `[a-z0-9_.-]*(?:token|secret|password|passwd|pwd|(?:api[ _-]?)?key|authorization|proxy[ _-]?auth|credential|bearer|pass|auth|cookie|session)[a-z0-9_.-]*`

var (
	opencodeEscapes       = strings.NewReplacer(`\\`, `\`, `\"`, `"`, `\/`, `/`, `\'`, `'`)
	opencodeURLUserinfo   = regexp.MustCompile(`(?i)([a-z][a-z0-9+.-]*://)[^\s/?#"\\]*@`)
	opencodeAuthValue     = regexp.MustCompile(`(?i)\b((?:bearer|basic)\s+)`)
	opencodeAuthHeader    = regexp.MustCompile(`(?i)((?:proxy[-_])?authorization[ \t]*[:=][ \t]*|(?:set[-_])?cookie[ \t]*:[ \t]*)`)
	opencodeQuotedHeader  = regexp.MustCompile(`(?i)(\\*["'](?:proxy[-_])?authorization\\*["'][ \t]*[:=][ \t]*|\\*["'](?:set[-_])?cookie\\*["'][ \t]*:[ \t]*)`)
	opencodeQuotedSecret  = regexp.MustCompile(`(?i)(["']` + opencodeSecretKey + `["']\s*[:=]\s*)`)
	opencodeSecretPair    = regexp.MustCompile(`(?i)(` + opencodeSecretKey + `\s*[:=]\s*)`)
	opencodeSecretFlag    = regexp.MustCompile(`(?i)(--?` + opencodeSecretKey + `[ \t]+)`)
	opencodeBareToken     = regexp.MustCompile(`(?i)\b(?:sk-|gh[a-z]_|github_pat_|xox[a-z]-|AKIA)[^\s"'\\]+`)
	opencodeOmittedStderr = regexp.MustCompile(`\n\.\.\. omitting [0-9]+ bytes \.\.\.\n`)
)

// opencodeListError turns a failed session-list subprocess into a bounded,
// redacted error. kiro reuses it, since both tools list sessions through
// their own CLI.
func opencodeListError(err error, stdout []byte) error {
	output := stdout
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) && len(strings.TrimSpace(string(exitErr.Stderr))) != 0 {
		output = exitErr.Stderr
		// The omitted middle may hold the key needed to redact the retained suffix.
		if opencodeOmittedStderr.Match(output) {
			output = []byte("[stderr omitted after truncation]")
		}
	}
	if len(output) > opencodeRedactionInputBytes {
		output = []byte("[output omitted after input limit]")
	}
	redact := func(text string) string {
		text = ansi.Strip(text)
		// Redact before unescaping so quotes inside a secret cannot end its value.
		for {
			if len(text) > opencodeRedactionInputBytes {
				return "[diagnostic omitted after input limit]"
			}
			// Overlapping matches must not erase a key before its value is redacted.
			masked := make([]bool, len(text))
			quotedEnds, literalEnds, secretEnds := opencodeValueEnds(text)
			lineEnds := make([]int, len(text)+1)
			lineEnd := len(text)
			for index := len(text); index >= 0; index-- {
				if index < len(text) && (text[index] == '\r' || text[index] == '\n') {
					lineEnd = index
				}
				lineEnds[index] = lineEnd
			}
			var headers, headerMatches [][]int
			for _, pattern := range []*regexp.Regexp{opencodeAuthHeader, opencodeQuotedHeader} {
				skipUntil := 0
				for _, match := range pattern.FindAllStringSubmatchIndex(text, -1) {
					start := match[3]
					end := quotedEnds[start]
					if end == 0 && pattern == opencodeAuthHeader {
						if lineEnds[start] == start && start > 0 && (text[start-1] == ' ' || text[start-1] == '\t') {
							start--
						}
						end = lineEnds[start]
					}
					if end <= start {
						continue
					}
					match[1], match[3] = end, start
					headerMatches = append(headerMatches, match)
					if match[0] >= skipUntil {
						headers = append(headers, match)
						skipUntil = end
					}
				}
			}
			headerEnds := make([]int, len(text))
			for _, header := range headers {
				for index := header[3]; index < header[1]; index++ {
					if headerEnds[index] == 0 || header[1] < headerEnds[index] {
						headerEnds[index] = header[1]
					}
				}
			}
			coverage := make([]int, len(text)+1)
			mask := func(matchStart, start, end int, clipHeader bool) {
				if boundary := headerEnds[matchStart]; clipHeader && boundary != 0 {
					end = min(end, boundary)
				}
				if start < end {
					coverage[start]++
					coverage[end]--
				}
			}
			for _, header := range headerMatches {
				mask(header[0], header[3], header[1], true)
			}
			for _, match := range opencodeURLUserinfo.FindAllStringSubmatchIndex(text, -1) {
				mask(match[0], match[3], match[1]-1, true)
			}
			for _, pattern := range []*regexp.Regexp{opencodeQuotedSecret, opencodeSecretPair, opencodeSecretFlag, opencodeAuthValue} {
				for _, match := range pattern.FindAllStringSubmatchIndex(text, -1) {
					matchStart := match[0]
					if pattern == opencodeSecretFlag && matchStart != 0 {
						if !strings.ContainsRune(" \t\n\f\r\"'", rune(text[matchStart-1])) {
							continue
						}
						matchStart--
						if headerEnds[matchStart] == match[0] {
							matchStart = match[0]
						}
					}
					start := match[1]
					end := secretEnds[start]
					if pattern == opencodeQuotedSecret {
						end = literalEnds[start]
					}
					clipHeader := pattern != opencodeSecretFlag || headerEnds[matchStart] != lineEnds[matchStart]
					mask(matchStart, start, end, clipHeader)
				}
			}
			depth := 0
			for index := range masked {
				depth += coverage[index]
				masked[index] = depth > 0
			}
			// Keep header delimiters so decoding passes retain the value boundary.
			for _, header := range headers {
				start, end := header[3], header[1]
				value := text[start:end]
				quoted := strings.TrimLeft(value, `\`)
				if quoted == "" || quoted[0] != '"' && quoted[0] != '\'' {
					continue
				}
				width := len(value) - len(quoted) + 1
				if len(value) < 2*width || value[:width] != value[len(value)-width:] {
					continue
				}
				for index := 0; index < width; index++ {
					masked[start+index], masked[end-index-1] = false, false
				}
			}
			var redacted strings.Builder
			for index := 0; index < len(text); index++ {
				if !masked[index] {
					redacted.WriteByte(text[index])
				} else if index == 0 || !masked[index-1] {
					redacted.WriteString("[REDACTED]")
				}
			}
			text = redacted.String()
			unescaped := opencodeEscapes.Replace(text)
			if unescaped == text {
				break
			}
			text = unescaped
		}
		// Token-like field names must survive decoding until their values are masked.
		text = opencodeBareToken.ReplaceAllString(text, "[REDACTED]")
		text = strings.Map(func(char rune) rune {
			if unicode.IsControl(char) {
				return ' '
			}
			return char
		}, text)
		return strings.Join(strings.Fields(text), " ")
	}
	detail := redact(string(output))
	// Keep the final 384 bytes so the failure survives verbose startup logs in MCP errors.
	const tailBytes = 384
	if len(detail) > tailBytes {
		detail = detail[len(detail)-tailBytes:]
		for !utf8.RuneStart(detail[0]) {
			detail = detail[1:]
		}
		detail = "..." + detail
	}
	message := redact(err.Error())
	if detail != "" {
		message += ": " + detail
	}
	return errors.New(message)
}

// candidate is a store entry that could be the session's conversation,
// ranked by write time so the earliest one created after launch wins.
type candidate struct {
	id      string
	modTime time.Time
}

// pickEarliest returns the id of the oldest candidate, i.e. the first
// conversation written after the session launched.
func pickEarliest(cands []candidate) (string, bool) {
	if len(cands) == 0 {
		return "", false
	}
	best := cands[0]
	for _, c := range cands[1:] {
		if c.modTime.Before(best.modTime) {
			best = c
		}
	}
	return best.id, true
}

// A read failure fails the scan: a skipped file could hide the conversation
// a snapshot has to record.
func firstLine(path string) (line []byte, err error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() {
		if closeErr := file.Close(); err == nil {
			err = closeErr
		}
	}()
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	if scanner.Scan() {
		return scanner.Bytes(), nil
	}
	return nil, scanErr(scanner)
}

// An oversized line is a record the scan cannot parse, not a file it cannot
// read, so it is skipped like any other malformed record.
func scanErr(scanner *bufio.Scanner) error {
	if errors.Is(scanner.Err(), bufio.ErrTooLong) {
		return nil
	}
	return scanner.Err()
}

// captureCodex scans rollout-*.jsonl files, each whose first line is a
// session_meta record carrying the session id and the directory it ran
// in. A file older than the launch cannot be this session's.
func captureCodex(root, cwd string, launchedAt time.Time, claimed map[string]bool) (string, bool) {
	return captureCandidates(codexCandidates(root, cwd, launchedAt.Add(-clockSlack), claimed))
}

func codexCandidates(root, cwd string, cutoff time.Time, claimed map[string]bool) ([]candidate, error) {
	if root == "" {
		return nil, os.ErrNotExist
	}
	wantCwd := resolvePath(cwd)
	var cands []candidate
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		name := d.Name()
		if !strings.HasPrefix(name, "rollout-") || !strings.HasSuffix(name, ".jsonl") {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if info.ModTime().Before(cutoff) {
			return nil
		}
		id, metaCwd, err := codexMeta(path)
		if err != nil {
			return err
		}
		if id == "" || resolvePath(metaCwd) != wantCwd || claimed[id] {
			return nil
		}
		cands = append(cands, candidate{id: id, modTime: info.ModTime()})
		return nil
	})
	return cands, err
}

// codexMeta reads the session id and cwd from a rollout's first line.
func codexMeta(path string) (id, cwd string, err error) {
	first, err := firstLine(path)
	if err != nil {
		return "", "", err
	}
	var line struct {
		Type    string `json:"type"`
		Payload struct {
			SessionID string `json:"session_id"`
			Cwd       string `json:"cwd"`
		} `json:"payload"`
	}
	if json.Unmarshal(first, &line) != nil || line.Type != "session_meta" || !sessionIDPattern.MatchString(line.Payload.SessionID) {
		return "", "", nil
	}
	return line.Payload.SessionID, line.Payload.Cwd, nil
}

// captureOpencode finds the conversation opencode minted for a session
// launched in cwd, reading ids and metadata from opencode's public CLI
// rather than its private storage. It inspects the most-recent sessions,
// keeps those whose directory matches and that were created at or after
// launch, and returns the earliest such conversation not already claimed.
func captureOpencode(cwd string, launchedAt time.Time, claimed map[string]bool) (string, bool) {
	entries, err := opencodeSessionListJSON(cwd, managerEnv)
	if err != nil {
		return "", false
	}
	cutoff := launchedAt.Add(-clockSlack)
	wantCwd := resolvePath(cwd)
	var cands []candidate
	for i, e := range entries {
		if i >= opencodeScanLimit {
			break
		}
		created := time.UnixMilli(e.Created)
		if !ValidSessionID(e.ID) || claimed[e.ID] || resolvePath(e.Directory) != wantCwd || created.Before(cutoff) {
			continue
		}
		cands = append(cands, candidate{id: e.ID, modTime: created})
	}
	return pickEarliest(cands)
}

// SupportsSessionFile reports whether a session store keeps conversations in
// a file a fork can load, which is what the {session_file} placeholder needs.
// gemini is the only store that does; codex and opencode fork by id.
func SupportsSessionFile(sessionStore string) bool {
	return sessionStore == "gemini"
}

// SessionFile locates the on-disk file holding a conversation, so a fork can
// hand it to a command that loads a file instead of an id (`gemini
// --session-file`). The tool's session_store selects the layout, so a tool
// that stores nothing forkable is refused rather than read as gemini.
func SessionFile(sessionStore, id string) (string, error) {
	if !SupportsSessionFile(sessionStore) {
		return "", fmt.Errorf("session_store %q keeps no session file to fork from", sessionStore)
	}
	return geminiSessionFileIn(geminiRoot(managerEnv), id)
}
