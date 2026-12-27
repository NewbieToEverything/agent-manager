# Privacy

agent-manager runs on your machine. It needs no account and sends no analytics. It keeps its data in local files, makes the network requests listed below, and sends crash reports only if you turn them on.

## Data on your machine

agent-manager stores data so it can list, restore and resume your sessions and keep your settings. Its data directory is:

| Platform | Default |
| --- | --- |
| macOS | `~/Library/Application Support/agent-manager` |
| Linux, WSL2 | `~/.config/agent-manager` |
| Windows | `%AppData%\agent-manager` |

`AGENT_MANAGER_CONFIG_DIR` sets a different directory. Otherwise, when `XDG_CONFIG_HOME` is set, the directory is `agent-manager` inside it.

`state.db` in that directory is a SQLite database. It holds:

- sessions: name, agent CLI, working directory, group, status, timestamps, launch options, the CLI's conversation id, worktree and branch, starting prompt, queued input, the last prompt sent through agent-manager, and the last screen of a session that was killed or archived
- groups, settings and key bindings
- review comments, with the file, line and code excerpt each refers to
- messages between sessions, the task list and file reservations
- saved prompts, SSH connections and environment profiles, including the values of their variables
- recent lifecycle hook failures

The database is not encrypted, so a token saved in an environment profile is stored as plain text. On macOS and Linux its permissions limit it to your user account (`0600`).

The directory also holds `hooks/` (settings, MCP and status files for the agent CLIs), `catalogs/` (cached model lists), cached release and message lists, the logs `stderr.log`, `hooks.log` and `serve.log`, and `hooks.toml` if you use lifecycle hooks.

Outside that directory:

- Pasted images are saved in `agent-manager-pastes` in the system temp directory, so the agent can open them.
- Starting a session writes a script to the temp directory. It can contain the prompt and environment variables, and it deletes itself when it runs.
- Worktrees are created next to the repository, in `<repo>-worktrees`.
- Some agent CLIs get an `agent-manager` MCP entry in their own user configuration.
- Verifying a downloaded update caches Sigstore data in `agent-manager/sigstore-tuf` in the user cache directory.

## Retention and deletion

Data stays until you delete it, with these exceptions:

- Messages between sessions are removed 24 hours after delivery, while agent-manager is running.
- File reservations expire after at most four hours, and are removed the next time reservations are listed.
- Pasted images are removed after seven days. agent-manager checks at startup and every 24 hours while it is open.
- `stderr.log` and `hooks.log` start over past 256 KiB. `serve.log` has no limit.

To delete data:

- **A session:** press `d`, or run `agent-manager delete`. This removes its database record, including its prompts, saved screen, review comments and messages, and its files in `hooks/`. Its worktree is removed too, unless it has work that exists nowhere else or another session uses it. Killing or archiving a session keeps the record.
- **A group or SSH connection:** press `d` on its row. On a group, this also deletes its subgroups and sessions.
- **A saved prompt:** press `d` on it in Settings > Sessions > **saved prompts**.
- **A task or environment profile:** run `agent-manager task delete` or `agent-manager env rm`.
- **Everything:** stop your sessions, quit agent-manager and delete the data directory. [Settings and state](docs/install.md#settings-and-state) has the commands and the entries to remove from other tools' configuration.

SQLite can keep deleted text in `state.db` until it reuses the space. Deleting the file removes it. Uninstalling agent-manager does not delete the data directory, and deleting a session does not delete the conversation history its agent CLI keeps.

## Network requests

Each service below receives your IP address and standard request metadata. The requests agent-manager makes on its own contain no prompts, session contents or file contents.

- **Update and message checks.** To show new releases and project messages, agent-manager reads its release list from `api.github.com` and [`docs/messages.json`](docs/messages.json) from `raw.githubusercontent.com`, at startup and every 10 minutes while it is open. The requests do not include your version, a token or session data. There is no setting that turns them off.
- **Package versions.** Once a newer release is out, a Homebrew, Scoop, winget or AUR install also reads the version its package source offers, from `formulae.brew.sh`, `raw.githubusercontent.com`, `api.github.com` or `aur.archlinux.org`. A mise install runs `mise latest`.
- **Updates you start.** agent-manager downloads the release and its build attestation from GitHub, and the Sigstore trusted root from `tuf-repo-cdn.sigstore.dev`, to verify the download. A Homebrew, mise or AUR install runs that package manager's upgrade command instead.
- **Git.** Creating a worktree session runs `git fetch` against that repository's remote, so the worktree starts from the latest commit. Turn off **fetch on spawn** in Settings > Sessions to stop this.
- **Bug reports and feature requests.** Settings opens a GitHub form in your browser. From a shell or an agent session, agent-manager shows a preview and, once it is confirmed, posts a public GitHub issue through `gh` or gives you a prefilled form. A report can include your agent-manager, operating system, tmux and agent CLI versions.
- **Connections you set up.** An SSH connection carries the prompts and screens of the sessions you use on that host. Lifecycle hooks run the commands you write. Installing a missing dependency or agent CLI runs its installer.

## Crash reports

Crash reporting is off by default. If you turn it on and agent-manager crashes, it sends a report to Sentry's EU region, so the maintainer can find and fix the crash.

A report contains an event id, the time, the agent-manager version, whether it is a release or development build, the operating system, the CPU architecture, and the function names, source files and line numbers of agent-manager's own code in the stack trace.

It does not contain the panic message, prompts, session contents, paths on your machine, environment variables, command arguments, or your host or user name. Sentry does see the connection's IP address.

Turn it on or off with **crash reports** in Settings > About / help, or from a shell:

```bash
agent-manager settings set crash_reports on
agent-manager settings set crash_reports off
```

`AGENT_MANAGER_CRASH_REPORTS` overrides the setting: `1` or `true` turns reporting on, and any other value turns it off. When reporting is on, `AGENT_MANAGER_SENTRY_DSN` sends reports to a different Sentry project.

## Agent CLIs

agent-manager starts the agent CLIs you installed, such as Claude Code, Codex and OpenCode, as processes on your machine, inside tmux (psmux on Windows). Each CLI uses its own login and talks to its provider directly. agent-manager does not proxy, intercept or collect that traffic.

To show status and previews, agent-manager reads the text in each session's terminal and some of the session files the CLIs keep on your machine. To learn which conversation Gemini CLI has open, it turns on Gemini's telemetry to a local file, without prompts, unless you already use that telemetry. This data is read on your machine, and only what is listed above is stored.

agent-manager gives agents tools that can read other sessions' screens and the shared task list. What an agent reads this way goes to its provider like the rest of its input.

What a CLI sends, and how its provider uses it, depends on that provider's privacy policy and your settings in the CLI.

## Contact

Ask privacy questions in [GitHub Issues](https://github.com/wainmann/agent-manager/issues). Issues are public, so leave out personal data. Report a vulnerability or data leak privately through [GitHub Security Advisories](https://github.com/wainmann/agent-manager/security/advisories/new).
