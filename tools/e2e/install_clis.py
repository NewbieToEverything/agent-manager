#!/usr/bin/env python3
"""Installs every agent CLI with the command its clis/<name>/cli.toml gives users.

For a disposable machine only: the installers change the home folder. Prints the PATH entries the
installers added, appends them to $GITHUB_PATH, or writes them to --path-file. Python 3.11+ standard library only.
"""
import argparse
import os
import platform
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


def definitions():
    for path in sorted((ROOT / 'clis').glob('*/cli.toml')):
        yield path.parent.name, tomllib.loads(path.read_text(encoding='utf-8'))


def install_command(install):
    package = install.get('windows_npm' if WINDOWS else 'npm') or install.get('npm')
    if package:
        return ['npm', 'install', '--global', *package.split()]
    if WINDOWS:
        command = install['windows']
        if command.startswith('winget '):
            command += ' --accept-source-agreements --accept-package-agreements --disable-interactivity'
        # Drawing its progress makes Windows PowerShell's downloads many times slower.
        command = "$ProgressPreference = 'SilentlyContinue'; " + command
        return ['powershell', '-NoProfile', '-ExecutionPolicy', 'Bypass', '-Command', command]
    return ['bash', '-c', install.get('unix_run') or install['unix']]


def environment(name):
    # Windows PowerShell started below PowerShell 7 finds the wrong modules through its module path.
    kept = {name: value for name, value in os.environ.items() if name.upper() != 'PSMODULEPATH'}
    if name == 'copilot' and (platform.system(), platform.machine()) == ('Darwin', 'x86_64'):
        # Later releases do not start on an Intel Mac: https://github.com/github/copilot-cli/issues/5782
        kept['VERSION'] = 'v1.0.127'
    return dict(kept, CI='1', KIRO_CLI_SKIP_SETUP='1')


def install(entry):
    name, definition = entry
    command = install_command(definition['install'])
    if command[0] == 'npm':
        command[0] = shutil.which('npm')
    code, output = 1, ''
    for wait in (0, 20, 60):
        # A vendor's download server can be busy for a moment.
        time.sleep(wait)
        with tempfile.TemporaryFile() as log:
            # A session of its own has no terminal to ask questions on.
            running = subprocess.Popen(command, stdin=subprocess.DEVNULL, stdout=log, stderr=subprocess.STDOUT,
                                       start_new_session=not WINDOWS,
                                       env=environment(name))
            try:
                code = running.wait(timeout=420)
            except subprocess.TimeoutExpired:
                running.kill()
                code = 'none, stopped after 7 minutes'
            log.seek(0)
            output = log.read().decode('utf-8', 'replace')
        if code == 0:
            break
    return name, code, output


def search_path():
    """PATH as a new shell of this user sees it, plus the folders the installers use."""
    if WINDOWS:
        import winreg
        entries = os.environ['PATH'].split(os.pathsep)
        for root, key in ((winreg.HKEY_CURRENT_USER, 'Environment'),
                          (winreg.HKEY_LOCAL_MACHINE, r'SYSTEM\CurrentControlSet\Control\Session Manager\Environment')):
            with winreg.OpenKey(root, key) as opened:
                try:
                    entries += os.path.expandvars(winreg.QueryValueEx(opened, 'Path')[0]).split(os.pathsep)
                except FileNotFoundError:
                    pass
        entries.append(str(Path(os.environ['LOCALAPPDATA'], 'Microsoft', 'WinGet', 'Links')))
        # Claude Code asks the user to add its folder.
        entries.append(str(Path.home() / '.local' / 'bin'))
    else:
        entries = os.environ['PATH'].split(os.pathsep)
        for shell in ('bash', 'zsh'):
            if shutil.which(shell):
                asked = subprocess.run([shell, '-lic', 'printf "\\n%s" "$PATH"'], stdin=subprocess.DEVNULL,
                                       capture_output=True, text=True)
                entries += asked.stdout.splitlines()[-1].split(os.pathsep) if asked.stdout else []
        entries += [str(Path.home() / each) for each in ('.local/bin', '.opencode/bin', '.grok/bin', '.bun/bin',
                                                      '.pi/agent/bin')]
    return list(dict.fromkeys(each for each in entries if each))


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--path-file', type=Path, help='store the PATH entries here, one on each line')
    args = parser.parse_args()
    wanted = [(name, each) for name, each in definitions() if not (WINDOWS and each.get('not_on_windows'))]
    by_npm = [entry for entry in wanted if install_command(entry[1]['install'])[0] == 'npm']
    others = [entry for entry in wanted if entry not in by_npm]
    # npm cannot run two global installs at once.
    with ThreadPoolExecutor(5) as pool:
        waiting = pool.map(install, others)
        results = [install(entry) for entry in by_npm] + list(waiting)
    path = search_path()
    missing = []
    for name, code, output in sorted(results):
        program = dict(wanted)[name]['command'].split()[0]
        found = shutil.which(program, path=os.pathsep.join(path))
        print(f'{"ok" if found else "FAIL"} {name}: installer exit {code}, {program} at {found}')
        if not found:
            missing.append(name)
        if not found or code != 0:
            print('\n'.join('    ' + line for line in output.splitlines()[-25:]))
    added = [each for each in path if each not in os.environ['PATH'].split(os.pathsep)]
    if args.path_file:
        args.path_file.write_text(''.join(each + '\n' for each in added), encoding='utf-8')
    elif os.environ.get('GITHUB_PATH'):
        # The last line becomes the first entry.
        with open(os.environ['GITHUB_PATH'], 'a', encoding='utf-8') as out:
            out.write(''.join(each + '\n' for each in reversed(added)))
    else:
        print('PATH additions: ' + os.pathsep.join(added))
    sys.exit(bool(missing))


if __name__ == '__main__':
    main()
