#!/usr/bin/env python3
"""Upgrade an isolated profile and its running session to a newer release build; Python standard library only."""
import argparse
import json
from pathlib import Path
import re
import shlex
import shutil
import tempfile
import time

from smoke import Sandbox, open_list


def install(binary, path):
    """Put binary at path the way the updater does, by renaming it over the old one."""
    staged = path.with_name('staged')
    shutil.copy2(binary, staged)
    staged.replace(path)


def session(sandbox):
    """The managed session, its pane and the pid of the shell in it."""
    return sandbox.tmux('list-panes', '-a', '-F', '#{session_name} #{pane_id} #{pane_pid}',
                        socket='agentmgr', check=False).stdout.strip()


def quit_manager(sandbox, name):
    """Quit with a zero exit, and clear the outer session for the next start."""
    sandbox.key('C-c')
    sandbox.wait_manager_exit('smoke:0.0', name)
    (sandbox.artifacts / 'manager-exit-code.txt').unlink()
    sandbox.tmux('kill-session', '-t', 'smoke')


def upgrade(sandbox, previous, binary, installed):
    install(previous, installed)
    open_list(sandbox, sandbox.home, installed)
    sandbox.key('T')
    terminal = re.search(r'terminal-\w+', sandbox.frame('previous-terminal', 'terminal-')).group()
    before = sandbox.wait('previous-session', lambda: session(sandbox), lambda panes: len(panes.split()) == 3)
    quit_manager(sandbox, 'previous-exit')

    install(binary, installed)
    sandbox.start_manager('smoke', sandbox.home, installed)
    sandbox.frame('updated', 'Updated to')
    sandbox.key('Escape')
    sandbox.frame('terminal-kept', terminal, 'Updated to')
    after = session(sandbox)
    if after != before:
        raise AssertionError(f'the session was {before!r} before the upgrade and is {after!r} after it')
    sandbox.key('Right')
    sandbox.frame('terminal-focused', 'focused · ctrl+q')
    # Only the shell that was running before the upgrade answers with that pid.
    answer = sandbox.home / 'shell-pid'
    sandbox.tmux('send-keys', '-l', '-t', 'smoke:0.0', f'echo $$ > {shlex.quote(str(answer))}')
    sandbox.key('Enter')
    sandbox.wait('same-shell', lambda: answer.read_text().strip() if answer.exists() else '',
                 lambda pid: pid == before.split()[-1])
    sandbox.key('C-q')
    sandbox.frame('terminal-left', terminal, 'focused · ctrl+q')
    quit_manager(sandbox, 'exit')


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--previous-binary', type=Path, required=True, help='release build to upgrade from')
    parser.add_argument('--binary', type=Path, required=True, help='newer release build to upgrade to')
    parser.add_argument('--artifacts', type=Path, help='new output directory (always retained)')
    args = parser.parse_args()
    artifacts = (args.artifacts or Path(tempfile.gettempdir()) / f'am-upgrade-{time.time_ns()}').resolve()
    started = time.monotonic()
    sandbox = Sandbox(artifacts)
    try:
        with tempfile.TemporaryDirectory() as directory:
            upgrade(sandbox, args.previous_binary, args.binary, Path(directory) / 'agent-manager')
        result = dict(status='passed', seconds=round(time.monotonic()-started, 2))
    except (Exception, KeyboardInterrupt) as error:
        result = dict(status='failed', error=str(error) or type(error).__name__,
                      capture_errors=sandbox.failure_frames(), seconds=round(time.monotonic()-started, 2))
    finally:
        cleanup_errors = sandbox.close()
    if cleanup_errors:
        result.update(status='failed', cleanup_errors=cleanup_errors, socket_dir=str(sandbox.socket_dir))
    (artifacts / 'result.json').write_text(json.dumps(result, indent=2) + '\n')
    print(json.dumps(dict(result, artifacts=str(artifacts))))
    return 0 if result['status'] == 'passed' else 1


if __name__ == '__main__':
    raise SystemExit(main())
