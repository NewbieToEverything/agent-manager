package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/BurntSushi/toml"
	"github.com/YoanWai/agent-manager/internal/deps"
	"github.com/YoanWai/agent-manager/internal/tmux"
)

// PollInterval is how often the manager reads every pane for status,
// preview and stats.
const PollInterval = 2 * time.Second

type Rule struct {
	State   string `toml:"state"`
	Pattern string `toml:"pattern"`
}

// CLI is an agent CLI the manager runs in a session: its definition, read
// from the cli.toml in its folder under clis/, and the code beside it.
//
// The rules that read its screen are matched top-down against the visible
// pane text (ANSI stripped); first match wins, except a matching waiting rule
// outranks a working match. A limit_line match is errored even when a
// turn-end summary or a limit dialog would otherwise settle the turn. When no
// rule matches, the newest turn decides: the content region is the text above
// the last activity_cutoff match (the CLI's input box). If the region's last
// content line, skipping chrome_line matches (blanks, separators, input-box
// borders), is a turn_end marker, the turn just ended: finished, or waiting
// when the line above it carries a question mark. A blocked_line there (e.g.
// an interrupt banner) also derives waiting. Otherwise default_status
// applies, and a region that changed since the previous poll counts as
// working (streaming output often renders without any spinner). A turn that
// closes without any turn_end marker still resolves: when a working region
// stops changing and nothing matches, its last content line decides finished
// versus waiting (question mark waits).
type CLI struct {
	Adapter `toml:"-"`
	// Label is the CLI's name as people write it.
	Label   string `toml:"label"`
	Command string `toml:"command"`
	// Icon is the CLI's one-cell mark in Nerd Fonts, empty when the font
	// has none.
	Icon string `toml:"icon"`
	// MinimumVersion is the oldest release of the CLI the launch, revive,
	// fork and catalog commands still work with. Empty skips the check.
	MinimumVersion string `toml:"minimum_version"`
	// Install is how to get the CLI on a machine that lacks it.
	Install deps.Recipe `toml:"install"`
	// NotOnWindows is why native Windows cannot run the CLI, empty when it can.
	NotOnWindows string `toml:"not_on_windows"`
	// WindowsScript is the PowerShell script beside the vendor's batch file
	// that the batch file only passes its arguments to. A pane runs the script.
	WindowsScript string `toml:"windows_script"`
	ReviveCommand string `toml:"revive_command"`
	PromptFlag    string `toml:"prompt_flag"`
	PromptMode    string `toml:"prompt_mode"`
	// SessionIDFlag makes a new session launch with an id we choose (e.g.
	// claude/grok/pi "--session-id <uuid>"), so revive can later resume that
	// exact conversation deterministically.
	SessionIDFlag string `toml:"session_id_flag"`
	// ResumeByIDCommand resumes a specific conversation; "{id}" is replaced
	// with the session's agent id. Preferred over ReviveCommand, which only
	// resumes the working directory's most recent conversation.
	ResumeByIDCommand string `toml:"resume_by_id_command"`
	// ResumePickerCommand launches the CLI's own session picker when revive
	// has no captured conversation id, instead of the blind revive_command
	// fallback, which resumes the directory's newest conversation.
	ResumePickerCommand string `toml:"resume_picker_command"`
	// ResumePickerKeys is typed into the pane once the CLI's composer shows,
	// for a picker that only exists inside the running TUI (opencode's
	// /sessions). Passing it as a prompt flag would submit it to the model
	// instead of opening the picker.
	ResumePickerKeys string `toml:"resume_picker_keys"`
	// ForkCommand creates a new conversation from an existing one. Templates
	// can use {id}, {session_file}, {new_id}, and {name}; Agent Manager quotes
	// each value. {session_file} needs the CLI's SessionFile. With {new_id}
	// and no {id}, its Fork makes the copy and names it, and the command opens
	// it.
	ForkCommand string `toml:"fork_command"`
	// ForkKeys forks from inside the running source, for a CLI that can only
	// fork there (muse's /fork). They are typed into the resting source, the
	// fork's id is read back through Forks, and ForkCommand opens the fork
	// through {new_id}.
	ForkKeys string `toml:"fork_keys"`
	// ConversationEnv is the variable the CLI names the conversation in for
	// every process it runs, which says whose conversation asks the manager
	// for something from outside a pane.
	ConversationEnv string `toml:"conversation_env"`
	// Daemon is how the arguments of the CLI's own daemon begin, the program
	// by its name: one process that runs conversations of every session.
	Daemon         []string `toml:"daemon"`
	DefaultStatus  string   `toml:"default_status"`
	ActivityCutoff string   `toml:"activity_cutoff"`
	TurnEnd        string   `toml:"turn_end"`
	// TurnQuestion marks a question block in a turn that has already ended.
	TurnQuestion string `toml:"turn_question"`
	ChromeLine   string `toml:"chrome_line"`
	BlockedLine  string `toml:"blocked_line"`
	TrailingNote string `toml:"trailing_note"`
	// ChromeBlock marks a row that owns the rows drawn under it, up to the
	// next blank row. Prompt echoes also own deeper-indented rows across
	// blank paragraphs. Quotes step over the whole block.
	ChromeBlock string `toml:"chrome_block"`
	// BusyLine marks work that outlives the turn which started it, such as
	// background agents. Matching it in the newest turn keeps a turn-end
	// summary from resolving to finished while that work runs. Its groups,
	// when it has any, count the units of work it waits on.
	BusyLine string `toml:"busy_line"`
	// BusyDone is the line a CLI prints when one unit of that work ends.
	// Once as many sit below the newest busy line as it counts, the work
	// has drained even though no newer turn summary followed.
	BusyDone string `toml:"busy_done"`
	// LimitLine is a usage or rate-limit banner. Matching it in the newest
	// turn is errored even when a turn-end summary or a limit dialog would
	// otherwise settle the turn.
	LimitLine string `toml:"limit_line"`
	// MessageStart marks the first line of a message the CLI prints, so a
	// caller quoting the last reply starts at its beginning rather than
	// its tail. CLIs without one quote the newest content line instead.
	MessageStart string `toml:"message_start"`
	// ToolResult marks the row a tool call's result is drawn under, which
	// a copied reply leaves out. Narrower than chrome_line, which every
	// caller drops: the row quote keeps these.
	ToolResult string `toml:"tool_result"`
	// InputPlaceholder is the hint a composer paints on its empty input
	// row; a draft matching it is the CLI's wording, not the user's.
	InputPlaceholder string `toml:"input_placeholder"`
	// UserEcho marks a line where the CLI echoes a submitted prompt into
	// its transcript, which is how the last thing sent to a session is
	// read back regardless of who typed it or from where. A group, when
	// the pattern has one, is the prompt itself.
	UserEcho string `toml:"user_echo"`
	// ToolRow marks a transcript row the CLI draws behind the same marker
	// as an echoed prompt (opencode's command, its output and a written
	// file share the prompt's gutter), so it never reads as the prompt.
	ToolRow string `toml:"tool_row"`
	// InputBox matches the CLI's composer while it takes input. A CLI that
	// sets it holds typed text, and keeps a waiting hook, whenever the pane
	// lacks it, so a dialog no rule knows still reads as one.
	InputBox string `toml:"input_box"`
	// DialogFooter is a line the CLI draws under its input marker while a
	// dialog owns the input box. It tells a dialog that reuses that marker
	// for its selected option from a draft typed at a resting composer, so
	// the rows below the marker join what the rules read.
	DialogFooter string `toml:"dialog_footer"`
	// DialogQuestion matches the row of a dialog that replaces the input box,
	// so the question sits under the input marker rather than above it. Its
	// first group is what a quote of the session's last reply shows.
	DialogQuestion string `toml:"dialog_question"`
	// BusyFooter is a line the CLI draws under its activity cutoff only
	// while a turn runs, so it reads as working on its own. A working rule
	// that matches without it belongs to a turn that died before printing
	// its end marker, which is errored.
	BusyFooter string `toml:"busy_footer"`
	// InputPrefix locates the composer's input row for the arrow-step pair
	// (Left leaving focus at the prompt head). It replaces the reuse of
	// activity_cutoff for that check, for CLIs whose input line carries no
	// marker the cutoff would find: pi composes on a bare blank row it
	// marks only with its own block cursor, and opencode on one of its
	// blank gutter rows whose blanks a draft replaces. Whether a caret on
	// such a row really sits at the prompt head also reads one row of
	// context above; see caretRowEndsAPromptHead.
	InputPrefix string `toml:"input_prefix"`
	// ComposerPlaceholder is the placeholder text a CLI paints inside its
	// empty composer, and a draft replaces. It serves the arrow-step pair
	// for CLIs whose terminal cursor never enters the composer: the real
	// caret cell cannot say where the composer's caret is, so the visible
	// placeholder is the evidence that it sits at the head of an empty
	// prompt. Left unfocuses only while the placeholder is on screen.
	ComposerPlaceholder string `toml:"composer_placeholder"`
	Rules               []Rule `toml:"rules"`
	// FitsHeight lets the manager shrink a normal-screen pane to the
	// preview's height, not only grow it. A CLI opts in once a height
	// shrink is measured to keep its scrollback. Codex clears it (#369).
	FitsHeight bool `toml:"fits_height"`
	// CatalogCommand is what Models starts to ask for models, efforts and
	// profiles.
	CatalogCommand string `toml:"catalog_command"`
	// ModelArgs, EffortArgs and ProfileArgs take {provider}, {model},
	// {effort} and {profile}; a launch line holding {choice} takes them there.
	ModelArgs   string `toml:"model_args"`
	EffortArgs  string `toml:"effort_args"`
	ProfileArgs string `toml:"profile_args"`
	// ModelEnv carries the model in the environment instead, as NAME=VALUE
	// with {model} written as a JSON string, for a CLI whose interactive
	// command takes no model flag. VALUE is a JSON object, which a launch
	// merges into the one the user keeps in NAME.
	ModelEnv string `toml:"model_env"`
	// Env is the environment WithChoice gives every launch line.
	Env map[string]string `toml:"-"`
	// Order is the CLI's place in the pickers.
	Order int `toml:"-"`
}

// Choice is what a session launches its CLI on; empty keeps the CLI's default.
type Choice struct {
	// Provider routes Model where the CLI picks per provider (hermes).
	Provider string
	Model    string
	Effort   string
	Profile  string
}

// Tool is a pane the manager provides itself rather than an agent. It
// stays out of the CLI pickers, and the keys that write into an agent's
// pane refuse it.
type Tool struct {
	Command       string `toml:"command"`
	DefaultStatus string `toml:"default_status"`
	InputPrefix   string `toml:"input_prefix"`
}

// TerminalTool is the tool the terminal key opens.
const TerminalTool = "terminal"

// AsCLI is the tool in the shape the shared launch path takes: its command,
// with none of an agent's resume, fork or model lines.
func (t Tool) AsCLI() CLI {
	return CLI{Command: t.Command, DefaultStatus: t.DefaultStatus, InputPrefix: t.InputPrefix}
}

type Config struct {
	CLIs  map[string]CLI
	Tools map[string]Tool
}

// testConfigDir is the directory this test process uses instead of the
// user config it started with. startupConfigEnv carries that user config
// to a subprocess, and startupXDGEnv the XDG_CONFIG_HOME it started with.
// A subprocess keeps a HOME, APPDATA, or XDG_CONFIG_HOME it was given, and
// a relative XDG_CONFIG_HOME still fails. An XDG_CONFIG_HOME the process
// inherited is the user config, so the planted directory still replaces it.
const startupConfigEnv = "AGENT_MANAGER_STARTUP_CONFIG"
const startupXDGEnv = "AGENT_MANAGER_STARTUP_XDG"

var (
	testConfigDir   string
	startupXDG      string
	startupXDGNoted bool
)

func init() {
	if !testing.Testing() || os.Getenv("AGENT_MANAGER_CONFIG_DIR") != "" {
		return
	}
	base, err := os.UserConfigDir()
	if err != nil {
		return
	}
	dir, err := os.MkdirTemp("", "agent-manager-test-")
	if err != nil {
		panic(err)
	}
	testConfigDir = dir
	startupXDG = os.Getenv("XDG_CONFIG_HOME")
	startupXDGNoted = true
	os.Setenv("AGENT_MANAGER_CONFIG_DIR", dir)
	os.Setenv(startupConfigEnv, base)
	os.Setenv(startupXDGEnv, startupXDG)
}

func Dir() (string, error) {
	if dir := chosenConfigDir(); dir != "" {
		return dir, nil
	}
	if base, ok := chosenXDG(); ok {
		// The same rejection os.UserConfigDir makes on a Unix Go that
		// checks the variable. Darwin's UserConfigDir never reads it.
		if !filepath.IsAbs(base) {
			return "", errors.New("path in $XDG_CONFIG_HOME is relative")
		}
		return filepath.Join(base, "agent-manager"), nil
	}
	base, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	if dir := harnessConfigDir(base); dir != "" {
		return dir, nil
	}
	return filepath.Join(base, "agent-manager"), nil
}

// chosenConfigDir is AGENT_MANAGER_CONFIG_DIR when this process asked for
// it. The directory planted for go test does not count once HOME, APPDATA,
// XDG_CONFIG_HOME, or their Darwin and Windows equivalents no longer
// resolve to the user config this process started with.
func chosenConfigDir() string {
	override := os.Getenv("AGENT_MANAGER_CONFIG_DIR")
	if override == "" {
		return ""
	}
	if testConfigDir != "" && override != testConfigDir {
		return override
	}
	if testConfigDir != "" {
		return ""
	}
	// A subprocess inherited the directory planted for the test. It applies
	// only while this process still resolves the user config recorded then.
	if startup := os.Getenv(startupConfigEnv); startup != "" {
		base, err := os.UserConfigDir()
		if err != nil || base != startup || xdgChanged(os.Getenv("XDG_CONFIG_HOME")) {
			return ""
		}
	}
	return override
}

// chosenXDG is XDG_CONFIG_HOME when this process set it to something other
// than the value it started with. The inherited value is the user config.
func chosenXDG() (string, bool) {
	base := os.Getenv("XDG_CONFIG_HOME")
	if !xdgChanged(base) || base == "" {
		return "", false
	}
	return base, true
}

func xdgChanged(base string) bool {
	if startupXDGNoted {
		return base != startupXDG
	}
	recorded, ok := os.LookupEnv(startupXDGEnv)
	if !ok {
		return base != ""
	}
	return base != recorded
}

func harnessConfigDir(base string) string {
	if !testing.Testing() || base != os.Getenv(startupConfigEnv) {
		return ""
	}
	if testConfigDir != "" {
		return testConfigDir
	}
	return os.Getenv("AGENT_MANAGER_CONFIG_DIR")
}

func dirInside(path, dir string) bool {
	rel, err := filepath.Rel(dir, path)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}

// WithChoice puts the choice's flags on every line that launches the CLI.
// A line the CLI leaves empty stays empty, so the fallbacks that read
// emptiness still take the same path.
func (cli CLI) WithChoice(choice Choice) CLI {
	flags := choice.flags(cli)
	cli.Env = choice.env(cli)
	cli.Command = placeChoice(cli.Command, flags)
	cli.ReviveCommand = placeChoice(cli.ReviveCommand, flags)
	cli.ResumeByIDCommand = placeChoice(cli.ResumeByIDCommand, flags)
	cli.ResumePickerCommand = placeChoice(cli.ResumePickerCommand, flags)
	cli.ForkCommand = placeChoice(cli.ForkCommand, flags)
	return cli
}

// choicePlaceholder puts the flags ahead of a subcommand that refuses them.
const choicePlaceholder = "{choice}"

func placeChoice(line, flags string) string {
	if line == "" {
		return ""
	}
	if before, after, found := strings.Cut(line, choicePlaceholder); found {
		return strings.TrimRight(before, " ") + flags + after
	}
	return line + flags
}

func (c Choice) flags(cli CLI) string {
	values := strings.NewReplacer(
		"{provider}", tmux.ShellQuote(c.Provider),
		"{model}", tmux.ShellQuote(c.Model),
		"{effort}", tmux.ShellQuote(c.Effort),
		"{profile}", tmux.ShellQuote(c.Profile),
	)
	var flags strings.Builder
	for _, arg := range []struct{ template, value string }{
		{cli.ProfileArgs, c.Profile},
		{cli.ModelArgs, c.Model},
		{cli.EffortArgs, c.Effort},
	} {
		if arg.template != "" && arg.value != "" {
			flags.WriteString(" " + values.Replace(arg.template))
		}
	}
	return flags.String()
}

func (c Choice) env(cli CLI) map[string]string {
	name, value, found := strings.Cut(cli.ModelEnv, "=")
	if !found || c.Model == "" {
		return nil
	}
	model, _ := json.Marshal(c.Model)
	return map[string]string{name: strings.ReplaceAll(value, "{model}", string(model))}
}

// ReadCLI reads a CLI's definition and joins it with the code beside it.
func ReadCLI(definition string, adapter Adapter) (CLI, error) {
	var cli CLI
	if err := decodeKnown(definition, &cli); err != nil {
		return CLI{}, err
	}
	cli.Adapter = adapter
	return cli, nil
}

// New is the configuration of these CLIs beside the manager's own tools.
func New(clis map[string]CLI) (Config, error) {
	var shipped struct {
		Tools map[string]Tool `toml:"tools"`
	}
	if err := decodeKnown(builtinTools, &shipped); err != nil {
		return Config{}, err
	}
	for name := range shipped.Tools {
		if _, both := clis[name]; both {
			return Config{}, fmt.Errorf("%q is defined as both a CLI and a tool; a session row names one or the other", name)
		}
	}
	cfg := Config{CLIs: clis, Tools: shipped.Tools}
	cfg.applyDefaults()
	return cfg, nil
}

// decodeKnown refuses a key the target has no field for, so a misspelled one
// fails to load rather than do nothing.
func decodeKnown(source string, target any) error {
	meta, err := toml.Decode(source, target)
	if err != nil {
		return err
	}
	if unknown := meta.Undecoded(); len(unknown) > 0 {
		return fmt.Errorf("unknown key %q", unknown[0].String())
	}
	return nil
}

func (c *Config) applyDefaults() {
	if c.CLIs == nil {
		c.CLIs = map[string]CLI{}
	}
	if c.Tools == nil {
		c.Tools = map[string]Tool{}
	}
	for name, cli := range c.CLIs {
		if cli.DefaultStatus == "" {
			cli.DefaultStatus = "idle"
			c.CLIs[name] = cli
		}
	}
	for name, tool := range c.Tools {
		if tool.DefaultStatus == "" {
			tool.DefaultStatus = "idle"
			c.Tools[name] = tool
		}
	}
}

// IsTool reports whether a session row runs one of the manager's own panes
// rather than an agent. A name in neither registry is not a tool.
func (c Config) IsTool(name string) bool {
	_, isTool := c.Tools[name]
	return isTool
}

// Pane is what a session row launches, revives and is read with: the CLI
// it names, or the tool's pane.
func (c Config) Pane(name string) (CLI, bool) {
	if cli, isCLI := c.CLIs[name]; isCLI {
		return cli, true
	}
	if tool, isTool := c.Tools[name]; isTool {
		return tool.AsCLI(), true
	}
	return CLI{}, false
}

// ToolNames lists the tools by name, so a list naming them reads the same
// on every run.
func (c Config) ToolNames() []string {
	return slices.Sorted(maps.Keys(c.Tools))
}

func (c Config) Terminal() (string, Tool) {
	return TerminalTool, c.Tools[TerminalTool]
}
