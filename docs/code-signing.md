# Code signing policy

Free code signing provided by [SignPath.io](https://signpath.io), certificate by [SignPath Foundation](https://signpath.org)

Only Windows binaries (`agent-manager.exe`, amd64 and arm64) built from this
repository by the project's GitHub Actions release workflow are signed under
this policy. Each release signing request requires approval by a maintainer.

## Team roles

- Committers and reviewers are the people with write access listed in
  [MAINTAINERS.md](../MAINTAINERS.md), the maintainer and collaborators.
- Approvers are the maintainers listed in [MAINTAINERS.md](../MAINTAINERS.md).

[Governance](../GOVERNANCE.md) defines access and review responsibilities.

## Privacy

agent-manager automatically contacts GitHub to check releases and retrieve the
project's message feed. Depending on the installation method, it also checks
package availability through Homebrew, Scoop, the Arch User Repository, or
mise. These requests expose the connection's IP address and standard request
metadata to the receiving services. They do not include session contents or
prompts. agent-manager does not send analytics.

Crash reporting is off by default. Opt in with the **crash reports** row in
Settings > About / help or `agent-manager settings set crash_reports on`. Set it to `off` to
opt out. `AGENT_MANAGER_CRASH_REPORTS=1` or `true` enables reporting, and `0` or
`false` disables it, overriding the stored choice. Other environment values
also disable it. `AGENT_MANAGER_SENTRY_DSN` selects another Sentry destination
only when reporting is enabled.

Opted-in panic reports go to Sentry's EU region by default. Reports contain
application function names, repo-relative source filenames and line numbers,
the application version, release/dev environment, OS and CPU architecture,
plus an event ID and timestamp. Panic messages and types, absolute paths
(including home and working directories), frame variables and source snippets,
agent display names, session and tmux identifiers, command arguments,
environment values, hostnames, user and request data, module lists, extra data
and breadcrumbs are omitted. This allowlist also removes tokens and personal
data contained in those fields. Code identifiers, including CLI names in stack
symbols, are preserved. Sentry receives the connection's IP address and standard
request metadata.
Normal errors, logs, analytics, tracing and release health are not collected.
Bubble Tea command panics caught inside its own recovery can only include the
reporting call's stack, rather than the original panic stack.
See [Configuration](configuration.md#crash-reports) for the controls.

User-requested operations can make additional network connections, including
updates and provenance verification, dependency installation, SSH connections,
and issue submission. Managed agent CLIs and configured hooks can contact their
own services under their own privacy policies and user configuration.

Service privacy policies include [GitHub](https://docs.github.com/en/site-policy/privacy-policies/github-general-privacy-statement),
[Homebrew](https://docs.brew.sh/Analytics#data),
[Arch Linux](https://terms.archlinux.org/docs/privacy-policy/),
and [Sentry](https://sentry.io/privacy/).
