#!/usr/bin/env python3
"""Drives a built agent-manager against every real agent CLI it supports.

It uses agent-manager's own commands only, so it runs the same on Linux, macOS, WSL and Windows. Each CLI gets
its own profile and tmux folder. No CLI is signed in, so each one stops at its own first screen: this proves
that agent-manager starts, reads, stops, revives, archives, restores and deletes the real program, not that a
model answers. Exits 1 when a CLI fails or is not installed. Python 3.11+ standard library only.
"""
import argparse
import json
import os
import shutil
import subprocess
import sys
import tempfile
import time
import tomllib
from concurrent.futures import ThreadPoolExecutor
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
WINDOWS = os.name == 'nt'
EXITED = 'agent-manager: agent exited'


class Drive:
    def __init__(self, cli, program, binary, evidence, own_home):
        self.cli, self.program, self.binary, self.evidence = cli, program, binary, evidence
        self.root = Path(tempfile.mkdtemp(prefix='amreal-', dir=None if WINDOWS else '/tmp'))
        self.home, self.repo, sockets = (self.root / name for name in ('home', 'repo', 't'))
        for folder in (self.home, self.repo, sockets):
            folder.mkdir()
        self.env = {name: value for name, value in os.environ.items()
                    # In CI some CLIs never open their screen.
                    if name != 'CI' and not name.startswith(('AGENT_MANAGER_', 'TMUX', 'GITHUB_', 'ACTIONS_'))}
        self.env.update(AGENT_MANAGER_CONFIG_DIR=str(self.root / 'profile'), GIT_CONFIG_GLOBAL=os.devnull,
                        # Kiro refuses `mcp add` without an account or a key.
                        KIRO_API_KEY='not-a-key',
                        # Its 30 seconds are too short for a first start on an arm64 Windows runner.
                        GROK_CONNECT_UI_TIMEOUT_SECS='120',
                        # An update would replace the installed release during the test.
                        COPILOT_AUTO_UPDATE='false')
        if not WINDOWS:
            self.env.update(TMUX_TMPDIR=str(sockets), TERM='xterm-256color', SHELL='/bin/sh')
        if not own_home:
            # The installed programs stay reachable through PATH. Their settings start empty.
            self.env.update(HOME=str(self.home), XDG_CONFIG_HOME=str(self.home / '.config'))
            # Claude Code asks its service before its first screen unless it looks set up.
            (self.home / '.claude.json').write_text(json.dumps({'hasCompletedOnboarding': True}))
        subprocess.run(['git', 'init', '--quiet'], cwd=self.repo, env=self.env, check=True)

    def manager(self, *args):
        done = subprocess.run([self.binary, *args, '--json'], env=self.env, cwd=self.repo, text=True,
                              encoding='utf-8', errors='replace', capture_output=True, timeout=180)
        if done.returncode:
            raise RuntimeError(f'{args[0]}: {(done.stderr or done.stdout).strip()[:400]}')
        return json.loads(done.stdout)

    def row(self, session):
        return next((row for row in self.manager('snapshot')['sessions'] if row['id'] == session), None)

    def screen(self, session):
        return self.manager('read', session)['output']

    def until(self, what, holds, seconds=60):
        end = time.monotonic() + seconds
        while time.monotonic() < end:
            if holds():
                return
            time.sleep(0.5)
        raise RuntimeError(f'{what}: not seen within {seconds}s, the screen says: {" ".join(self.last.split())[-400:]}')

    def started(self, session, stays=True):
        def drawn():
            try:
                self.last = self.screen(session)
            except RuntimeError as error:
                # tmux can take longer than the manager waits while the machine starts three CLIs.
                self.last = str(error)
                return False
            return len(self.last.split()) >= 3
        # Kiro looks for its service for about a minute before it draws.
        self.until('its first screen', drawn, seconds=150)
        # Without an account there is no conversation to go on with, so some CLIs say so and quit after a revive.
        if not stays:
            return
        time.sleep(3)
        self.last = self.screen(session)
        if EXITED in self.last or not self.row(session)['running']:
            raise RuntimeError(f'{self.program} quit by itself: {" ".join(self.last.split())[-400:]}')

    def run(self):
        self.last = ''
        if not shutil.which(self.program):
            raise RuntimeError(f'{self.program} is not installed')
        session = self.manager('spawn', '--tool', self.cli, '--name', f'real-{self.cli}', '--directory', str(self.repo))
        session = session.get('session', session)['id']
        try:
            self.started(session)
            (self.evidence / f'{self.cli}.txt').write_text(self.last, encoding='utf-8')
            self.manager('kill', session)
            self.until('stopped by kill', lambda: not self.row(session)['running'])
            self.manager('revive', session)
            self.started(session, stays=False)
            self.manager('archive', session)
            self.until('archived and stopped', lambda: self.row(session)['archived'] and not self.row(session)['running'])
            self.manager('archive', session, '--restore')
            self.until('restored and running', lambda: not self.row(session)['archived'] and self.row(session)['running'])
        finally:
            if self.row(session):
                self.manager('kill', session)
        self.manager('delete', session)
        self.until('deleted', lambda: self.row(session) is None)

    def close(self):
        if not WINDOWS:
            subprocess.run(['tmux', '-L', 'agentmgr', 'kill-server'], env=self.env, capture_output=True)
        shutil.rmtree(self.root, ignore_errors=True)


def drive(cli, program, binary, evidence, own_home):
    began = time.monotonic()
    each = Drive(cli, program, binary, evidence, own_home)
    try:
        each.run()
        problem = None
    except Exception as error:
        problem = str(error) or type(error).__name__
    finally:
        each.close()
    return cli, problem, time.monotonic() - began


def main():
    known = {}
    for path in sorted((ROOT / 'clis').glob('*/cli.toml')):
        definition = tomllib.loads(path.read_text(encoding='utf-8'))
        if not (WINDOWS and definition.get('not_on_windows')):
            known[path.parent.name] = definition['command'].split()[0]
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--binary', required=True)
    parser.add_argument('--evidence', type=Path, default=Path(tempfile.gettempdir()) / 'am-real-clis')
    parser.add_argument('--only', nargs='*', choices=sorted(known), default=sorted(known))
    parser.add_argument('--at-once', type=int, default=3)
    parser.add_argument('--own-home', action='store_true', default=WINDOWS,
                        help='run in this home folder, for a disposable machine. macOS keeps the keychain there')
    args = parser.parse_args()
    args.evidence.mkdir(parents=True, exist_ok=True)
    binary = str(Path(args.binary).resolve())
    with ThreadPoolExecutor(args.at_once) as pool:
        results = list(pool.map(lambda cli: drive(cli, known[cli], binary, args.evidence, args.own_home), args.only))
    for cli, problem, seconds in results:
        print(f'{"FAIL" if problem else "ok"} {cli} {seconds:.0f}s{": " + problem if problem else ""}')
    sys.exit(any(problem for _, problem, _ in results))


if __name__ == '__main__':
    main()
