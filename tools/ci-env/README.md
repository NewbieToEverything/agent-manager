# Prebuilt test environments

CI runs on GitHub-hosted runners, which start clean every time. What the tests need on them is installed ahead of
time and stored as workflow artifacts, so a normal run restores it and installs nothing.

- [ci.yml](../../.github/workflows/ci.yml) asks once which layers are missing, builds those, and runs every test.
- [environments.yml](../../.github/workflows/environments.yml) builds the missing layers of one machine. `ci.yml` calls it.
- [environments.py](environments.py) names the machines and layers, and decides whether a stored one can be reused.
- [layer.py](layer.py) packs what an installation added to a runner and restores it. WSL machines are exported and imported whole.

## When a layer is built

A machine is made of layers, such as the Go packages, tmux and the agent CLIs. Each is stored on its own.

| Run | What happens |
| --- | --- |
| Pull request | Reuses the newest layers built on `main`. |
| Pull request that changes an install definition | Builds the layers that change touches, once. Later pushes to the same branch reuse them. |
| Push to `main` that changes an install definition | Builds the missing layers and leaves them for later runs. |
| Nightly run | Installs every machine from scratch, tests it, and leaves it for later runs. |

`MACHINES` in `environments.py` names the files that define each layer. The agent CLIs also follow `install_clis.py` and
the `command` and `[install]` part of each `clis/*/cli.toml`, and the Go layers the Go version in `go.mod`. The agent CLI
layer is stored only after every CLI on it has started, stopped, revived and archived. A failed nightly build therefore
leaves the previous layers in use. They expire after five days, and a run that finds none builds its own.

A run takes artifacts of this repository's `main`, or of its own branch in this repository. A pull request from a fork
takes those of `main` alone, and nothing reads what it builds. Jobs hold a read-only token and no secrets. Release builds
use none of this.

Go modules added since the last build are downloaded by the job that needs them.

## What is covered

| Platform | Test suite | Terminal and SSH scenarios | Agent CLIs |
| --- | --- | --- | --- |
| Linux x64 | `test-linux`, `tmux *` | `e2e`, `tmux *` | all 14 |
| Linux arm64 | `tests (linux arm64)` | same job | all 14 |
| macOS arm64 | `test-macos` | `real-clis (macos)` | all 14 |
| macOS x64 | `tests (macos x64)` | `real-clis (macos-intel)` | all 14 |
| Windows x64 | `test-windows` | `real-clis (windows)`, `ssh-windows-client` | 13, Command Code does not support Windows |
| Windows arm64 | `tests (windows arm64)` | `real-clis (windows-arm)` | 13, as above |
| WSL 2 x64 | `wsl2 (tests)` | `wsl2 (scenarios)` | all 14 |

- **tmux:** 3.1c, 3.2a, 3.3a, 3.4, 3.5a, 3.7c and 3.8a from source, 3.6 of Ubuntu, and the current one of Homebrew on Apple silicon.
- **psmux:** 3.4.0, on x64 and arm64.
- **Shells:** sh, bash, zsh, fish and dash on macOS and WSL 2, those of the runner on Linux, PowerShell 7 on Windows.
- **SSH clients:** OpenSSH on Linux, macOS and WSL 2, and the `ssh.exe` of Windows against a Linux host.

Not covered:

- **The current Copilot on macOS x64.** Releases after 1.0.127 [do not start on an Intel Mac](https://github.com/github/copilot-cli/issues/5782),
  so `install_clis.py` installs 1.0.127 there until that is fixed.
- **Signed-in CLIs and model answers.** They need accounts, and a pull request from a fork must not reach any.
- **Terminal programs** such as Ghostty or Windows Terminal. The scenarios read the frames through tmux and psmux.
- **The other terminal scenarios on native Windows.** `windows_smoke.py` covers the list, Help, groups, a terminal and the
  focused view. The rest need a POSIX terminal.
- **WSL 2 on arm64, and `ssh.exe` of Windows arm64.** [setup-wsl](https://github.com/Vampire/setup-wsl/issues/74) does not work on
  GitHub's arm64 Windows runners yet.
