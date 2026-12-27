# Security Policy

## Supported versions

Security fixes land on the latest release. Upgrade to the newest version before reporting, in case the issue is already fixed.

| Version | Supported |
|---------|-----------|
| Latest release | ✅ |
| Older releases | Upgrade to latest |

## Reporting a vulnerability

Report privately through GitHub: **[Report a vulnerability](https://github.com/wainmann/agent-manager/security/advisories/new)**. That opens a private advisory visible only to the maintainer.

Please include:

- What an attacker can do, and what they need to already have (local shell, a crafted repo, a malicious config, a hostile agent).
- Steps to reproduce, with the smallest input that triggers it.
- Version (`agent-manager --version`), OS, and tmux version.

You get an acknowledgement within 72 hours and an assessment within a week. Fixes ship in the next release, with credit in the advisory if you want it.

Keep the report private until a fix is released.

## What agent-manager touches

Useful context when judging whether something is a vulnerability:

- **tmux sessions.** The manager creates and drives sessions on its own tmux socket, and reads the visible text of each pane to derive status and render the preview. Pane content is treated as data, not commands.
- **Process spawning.** Sessions launch the CLI commands built into the binary, and the editor key runs the command set in Settings. Both run as you. Pressing `u` on a package-manager install runs that manager's upgrade command and then the installed binary with `--version`. A mise install also runs `mise latest` while a newer release is known, and `mise which` after an upgrade.
- **Local state.** Settings and state (`state.db`, SQLite) live in your OS user config directory. Session names, group paths, working directories, and review targets are stored there.
- **Generated agent config.** Launching Claude Code, Codex, OpenCode, Grok, Gemini, Antigravity, Command Code, Muse Code, Cursor CLI, Kiro CLI, GitHub Copilot CLI, or an MCP-enabled Hermes tool writes or registers generated settings or MCP configuration so the agent gets the agent-manager MCP tools. Cursor CLI's entry is written to `~/.cursor/mcp.json`. Kiro CLI's entry is added with `kiro-cli mcp add --scope global`, which writes `~/.kiro/settings/mcp.json`. GitHub Copilot CLI reads its entry from a file in the manager's own directory, passed with `--additional-mcp-config`, and loads a plugin from that directory with `--plugin-dir` whose hooks report the conversation it is on. Claude Code also gets generated hook settings that report its status.
- **MCP server.** `agent-manager mcp` speaks stdio to the agent in its own session and exposes session, group, task, reservation, terminal, messaging, and review operations. It identifies the calling session from its environment and scopes destructive terminal operations to the caller's own nested terminals.
- **Git repositories.** Review mode runs read-only git commands against the repo a session declares or that ranking picks.
- **Network.** At startup and every 10 minutes while the manager runs, it makes two unauthenticated GET requests, each skipped while its cached answer is less than 10 minutes old. One goes to the GitHub Releases API (`api.github.com/repos/wainmann/agent-manager/releases`) for newer versions and their release notes. The other reads the message feed, `docs/messages.json` on `main` (`raw.githubusercontent.com/wainmann/agent-manager`). Neither request carries your version, a token, or session data. The only extra header is the ETag of the cached answer (`If-None-Match`), and the releases request also sends `Accept: application/vnd.github+json`. Which feed messages apply to your version is decided locally. `r` in Messages sends both right away. While a newer release is known, a package-manager install also reads the version its own channel publishes, through one unauthenticated GET with the same 10 minute cache: `formulae.brew.sh` for the Homebrew formula, `raw.githubusercontent.com/YoanWai/homebrew-tap` for the cask, `raw.githubusercontent.com/YoanWai/scoop-bucket` for Scoop, `api.github.com/repos/microsoft/winget-pkgs` for winget, and `aur.archlinux.org` for the AUR. `agent-manager update` asks the Releases API again, and an in-place update downloads the release archive and `checksums.txt` from `github.com/wainmann/agent-manager/releases`. Before it replaces the binary, it reads the archive's build provenance from the GitHub attestations API (`api.github.com/repos/wainmann/agent-manager/attestations`, unauthenticated) and downloads each attestation bundle from the short-lived signed URL GitHub returns for it. It also downloads the Sigstore trusted root from `tuf-repo-cdn.sigstore.dev`, cached under the user cache directory. The update stops unless the attestation was signed by `release.yml` running on the tag being installed. If GitHub or Sigstore cannot be reached, the update also stops and the installed binary stays as it was.

Findings that involve one of these crossing a trust boundary in a way the docs do not describe are exactly what this policy is for.

## Out of scope

- Behavior of the AI agents themselves (Claude Code, Codex, OpenCode, Grok, Gemini, Antigravity, Pi, Command Code, Hermes, Muse Code, Oh My Pi, Cursor CLI, Kiro CLI, GitHub Copilot CLI). Report those to their maintainers.
- Anything requiring an attacker to already have write access to your config file or your shell.
