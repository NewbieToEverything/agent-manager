#!/usr/bin/env python3
"""Opens a managed terminal under each login shell of this machine, runs a command in it and closes it.

Every shell gets its own home folder, profile and tmux folder. Exits 1 when a shell fails or a required one is not
installed. Not for Windows, where each pane is PowerShell. Python 3.9+ standard library only.
"""
import argparse
import json
import os
import shutil
import subprocess
import sys
import tempfile
import time
from pathlib import Path

SHELLS = ('sh', 'bash', 'zsh', 'fish', 'dash')


def check(shell, program, binary, artifacts):
    root = Path(tempfile.mkdtemp(prefix='amsh-', dir='/tmp'))
    home, sockets = root / 'home', root / 't'
    home.mkdir()
    sockets.mkdir()
    # Without it zsh asks a new user to configure it first.
    (home / '.zshrc').touch()
    env = {name: value for name, value in os.environ.items()
           if not name.startswith(('AGENT_MANAGER_', 'TMUX', 'XDG_', 'ZDOTDIR'))}
    env.update(HOME=str(home), AGENT_MANAGER_CONFIG_DIR=str(root / 'profile'), TMUX_TMPDIR=str(sockets), SHELL=program,
               TERM='xterm-256color')

    def manager(*args):
        done = subprocess.run([binary, 'terminal', *args], env=env, cwd=home, text=True, capture_output=True, timeout=60)
        if done.returncode:
            raise RuntimeError(f'{args[0]}: {(done.stderr or done.stdout).strip()}')
        return done.stdout

    screen = ''
    try:
        terminal = json.loads(manager('create', '--name', shell, '--directory', str(home), '--json'))['id']
        answer = home / 'answer'
        # The process that runs the command, not $SHELL, says which shell the pane holds.
        manager('send', terminal, '--command', f"sh -c 'ps -o comm= -p $PPID' > {answer}")
        end = time.monotonic() + 20
        while time.monotonic() < end and not (answer.exists() and answer.read_text().strip()):
            time.sleep(0.2)
        screen = manager('read', terminal)
        found = Path(answer.read_text().strip().lstrip('-')).name if answer.exists() else 'nothing'
        if found != shell:
            raise RuntimeError(f'the command ran under {found}')
        manager('close', terminal)
        return None
    except (RuntimeError, subprocess.TimeoutExpired) as error:
        return f'{error}, the screen says: {" ".join(screen.split())[-300:]}'
    finally:
        (artifacts / f'{shell}.txt').write_text(screen, encoding='utf-8')
        subprocess.run(['tmux', '-S', str(sockets / f'tmux-{os.getuid()}' / 'agentmgr'), 'kill-server'], env=env,
                       capture_output=True)
        shutil.rmtree(root, ignore_errors=True)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--binary', required=True)
    parser.add_argument('--artifacts', type=Path, required=True)
    parser.add_argument('--require', nargs='*', choices=SHELLS, default=[])
    args = parser.parse_args()
    args.artifacts.mkdir(parents=True, exist_ok=True)
    failed = False
    for shell in SHELLS:
        program = shutil.which(shell)
        if not program:
            print(f'{"FAIL" if shell in args.require else "skip"} {shell}: not installed')
            failed = failed or shell in args.require
            continue
        problem = check(shell, program, str(Path(args.binary).resolve()), args.artifacts)
        print(f'{"FAIL" if problem else "ok"} {shell}{": " + problem if problem else ""}')
        failed = failed or bool(problem)
    sys.exit(failed)


if __name__ == '__main__':
    main()
