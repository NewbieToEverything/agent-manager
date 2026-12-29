#!/usr/bin/env python3
"""Drives the manager's own screen on native Windows, inside a psmux pane of its own.

It opens Help, makes a group, opens a terminal under PowerShell, runs a command in it from the focused view, folds the
group and quits. The profile and both psmux namespaces belong to this run. Python 3.11+ standard library only.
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

OUTER = 'am-windows-smoke'


class Smoke:
    def __init__(self, binary, artifacts):
        self.binary, self.artifacts = binary, artifacts
        self.root = Path(tempfile.mkdtemp(prefix='amwin-'))
        self.repo = self.root / 'repo'
        self.repo.mkdir()
        self.env = {name: value for name, value in os.environ.items()
                    if not name.startswith(('AGENT_MANAGER_', 'TMUX', 'PSMUX_'))}
        closed = 'http://127.0.0.1:1'
        # Nothing the manager fetches may open a card over the list.
        self.env.update(AGENT_MANAGER_CONFIG_DIR=str(self.root / 'profile'), NO_COLOR='1', HTTP_PROXY=closed,
                        HTTPS_PROXY=closed)
        subprocess.run(['git', 'init', '--quiet'], cwd=self.repo, env=self.env, check=True)

    def psmux(self, *args, check=True):
        done = subprocess.run(['psmux', '-L', OUTER, *args], env=self.env, text=True, encoding='utf-8', errors='replace',
                              capture_output=True, timeout=30)
        if check and done.returncode:
            raise RuntimeError(f'psmux {args[0]}: {(done.stderr or done.stdout).strip()}')
        return done.stdout

    def screen(self):
        return self.psmux('capture-pane', '-p', '-t', 'smoke')

    def key(self, *keys):
        self.psmux('send-keys', '-t', 'smoke', *keys)

    def wait(self, step, holds, seconds=30):
        end = time.monotonic() + seconds
        while True:
            screen = self.screen()
            if holds(screen):
                (self.artifacts / f'{step}.txt').write_text(screen, encoding='utf-8')
                return screen
            if time.monotonic() > end:
                (self.artifacts / f'{step}-failure.txt').write_text(screen, encoding='utf-8')
                raise RuntimeError(f'{step}: not seen within {seconds}s')
            time.sleep(0.3)

    def run(self):
        code, answer = self.root / 'exit-code', self.root / 'answer'
        launch = self.root / 'launch.ps1'
        launch.write_text(f"& '{self.binary}'\nSet-Content -LiteralPath '{code}' $LASTEXITCODE\n", encoding='utf-8-sig')
        self.psmux('new-session', '-d', '-s', 'smoke', '-x', '110', '-y', '30', '-c', str(self.repo), '--',
                   'pwsh', '-NoLogo', '-NoProfile', '-NoExit', '-ExecutionPolicy', 'Bypass', '-File', str(launch))
        self.wait('list', lambda screen: 'A G E N T' in screen)
        self.key('?')
        self.wait('help', lambda screen: '? Keys' in screen)
        self.key('Escape')
        self.wait('help-closed', lambda screen: 'A G E N T' in screen and '? Keys' not in screen)
        self.key('g')
        self.wait('group-form', lambda screen: 'New Group' in screen)
        self.key('-l', 'smoke-group')
        self.wait('group-named', lambda screen: 'smoke-group' in screen)
        self.key('Enter')
        self.wait('group-made', lambda screen: 'smoke-group' in screen and 'New Group' not in screen)
        self.key('t')
        self.wait('terminal', lambda screen: 'terminal-' in screen)
        self.key('Right')
        self.wait('focused', lambda screen: 'focused' in screen and 'PS ' in screen)
        self.key('-l', f"Set-Content -LiteralPath '{answer}' ready")
        self.key('Enter')
        self.wait('command-ran', lambda _: answer.exists() and answer.read_text().strip() == 'ready')
        self.key('C-q')
        self.wait('unfocused', lambda screen: 'focused' not in screen)
        self.key('C-c')
        self.wait('quit', lambda _: code.exists() and code.read_text().strip() == '0')

    def close(self):
        try:
            for terminal in self.terminals():
                subprocess.run([self.binary, 'terminal', 'close', terminal], env=self.env, cwd=self.repo,
                               capture_output=True, timeout=60)
        finally:
            self.psmux('kill-server', check=False)
            shutil.rmtree(self.root, ignore_errors=True)

    def terminals(self):
        done = subprocess.run([self.binary, 'snapshot', '--json'], env=self.env, cwd=self.repo, text=True,
                              encoding='utf-8', capture_output=True, timeout=60)
        return [each['id'] for each in json.loads(done.stdout)['terminals']] if done.returncode == 0 else []


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--binary', required=True)
    parser.add_argument('--artifacts', type=Path, required=True)
    args = parser.parse_args()
    args.artifacts.mkdir(parents=True, exist_ok=True)
    began, problem = time.monotonic(), None
    smoke = Smoke(str(Path(args.binary).resolve()), args.artifacts)
    try:
        smoke.run()
    except (RuntimeError, subprocess.TimeoutExpired) as error:
        problem = str(error)
        print(smoke.screen())
    finally:
        smoke.close()
    print(f'{"FAIL" if problem else "ok"} windows smoke {time.monotonic() - began:.0f}s{": " + problem if problem else ""}')
    sys.exit(bool(problem))


if __name__ == '__main__':
    main()
