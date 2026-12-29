#!/usr/bin/env python3
"""Finds the prebuilt test machines a workflow run can reuse, and names the layers it has to build.

Each layer of a machine is a workflow artifact named after a hash of what defines that layer, so a change rebuilds the
layers it touches. A run reuses what main built. A run of a branch of this repository also reuses what earlier runs of
that branch built. A fork reuses main's alone. Python 3.11+ standard library and the gh program only.
"""
import argparse
import hashlib
import json
import os
import shutil
import subprocess
import time
import tomllib
from concurrent.futures import ThreadPoolExecutor
from pathlib import Path

from layer import restore

ROOT = Path(__file__).resolve().parents[2]
# The runner, the WSL distribution, and for each layer the files that define it.
MACHINES = {
    'linux-x64': ('ubuntu-latest', '', {'go': ['build_go.sh'], 'mux': ['install_tmux.sh'],
                                        'checks': ['install_checks.sh'], 'clis': ['build_clis.ps1']}),
    'linux-arm64': ('ubuntu-26.04-arm', '', {'go': ['build_go.sh'], 'clis': ['build_clis.ps1']}),
    'macos-arm64': ('macos-latest', '', {'go': ['build_go.sh'], 'mux': ['install_brew.sh'], 'clis': ['build_clis.ps1']}),
    'macos-x64': ('macos-26-intel', '', {'go': ['build_go.sh'], 'mux': ['install_macos_intel.sh'],
                                       'clis': ['build_clis.ps1']}),
    'windows-x64': ('windows-latest', '', {'go': ['build_go.sh'], 'mux': ['install_psmux.ps1'], 'clis': ['build_clis.ps1']}),
    'windows-arm64': ('windows-11-arm', '', {'go': ['build_go.sh'], 'mux': ['install_psmux.ps1'], 'clis': ['build_clis.ps1']}),
    'wsl2': ('windows-latest', 'Ubuntu-24.04', {'base': ['build_wsl.ps1', 'wsl_base.sh'],
                                                'clis': ['build_wsl.ps1', 'wsl_base.sh']}),
    'wsl1': ('windows-latest', 'Ubuntu-22.04', {'ssh': ['build_wsl.ps1', 'wsl_ssh.sh']}),
}
# What building a layer needs from the same machine.
NEEDS = {'checks': ('go',), 'clis': ('go', 'mux', 'base')}


def key(machine, layer, root=ROOT):
    runner, distribution, layers = MACHINES[machine]
    digest = hashlib.sha256(json.dumps([machine, layer, runner, distribution]).encode())
    files = [*layers[layer], *([] if distribution else ['layer.py'])]
    paths = [root / 'tools/ci-env' / name for name in files]
    if layer == 'clis':
        paths.append(root / 'tools/e2e/install_clis.py')
        for path in sorted(root.glob('clis/*/cli.toml')):
            definition = tomllib.loads(path.read_text(encoding='utf-8'))
            digest.update(json.dumps([path.parent.name, definition['command'], definition.get('not_on_windows'),
                                      definition['install']], sort_keys=True).encode())
    for path in paths:
        digest.update(path.read_bytes().replace(b'\r', b''))
    if layer in ('go', 'checks') or machine == 'wsl2':
        lines = (root / 'go.mod').read_text(encoding='utf-8').splitlines()
        digest.update(next(line for line in lines if line.startswith('go ')).encode())
    return digest.hexdigest()[:16]


def artifact(machine, layer):
    return f'env-{machine}-{layer}-{key(machine, layer)}'


def reusable_run(artifacts, branch=None):
    """The run behind the newest usable artifact. A fork can name its branch main too."""
    def usable(each, name):
        run = each['workflow_run']
        return not each['expired'] and run['head_branch'] == name and run['head_repository_id'] == run['repository_id']
    for name in ('main', branch):
        found = [each for each in artifacts if name and usable(each, name)]
        if found:
            newest = max(found, key=lambda each: each['created_at'])
            return newest['workflow_run']['id'], f'{name}, {newest["created_at"]}'
    return None


def named(name):
    found = subprocess.run(['gh', 'api', f'repos/{os.environ["GITHUB_REPOSITORY"]}/actions/artifacts?per_page=100&name={name}'],
                           check=True, capture_output=True, text=True)
    return json.loads(found.stdout)['artifacts']


def resolve(fresh, branch, run, find=named):
    layers = [(machine, layer) for machine, (_, _, known) in MACHINES.items() for layer in known]
    with ThreadPoolExecutor(8) as pool:
        found = dict(zip(layers, pool.map(lambda each: None if fresh else reusable_run(find(artifact(*each)), branch), layers)))
    sources, outputs = {}, {}
    for (machine, layer), reused in found.items():
        sources[f'{machine}/{layer}'] = {'name': artifact(machine, layer), 'run': reused[0] if reused else run}
        print(f'{machine}/{layer}: ' + (f'reused from {reused[1]}, run {reused[0]}' if reused else 'built in this run'))
    for machine, (runner, distribution, known) in MACHINES.items():
        build = {layer: artifact(machine, layer) for layer in known if not found[machine, layer]}
        restore = {need for layer in build for need in NEEDS.get(layer, ()) if need in known and need not in build}
        outputs[machine] = json.dumps({'runner': runner, 'distribution': distribution, 'build': build,
                                       'restore': ' '.join(f'{machine}/{each}' for each in sorted(restore))}) if build else ''
    return {'sources': json.dumps(sources), **outputs}


def download(layer, source, folder):
    for wait in (0, 10, 30):
        time.sleep(wait)
        done = subprocess.run(['gh', 'run', 'download', str(source['run']), '--repo', os.environ['GITHUB_REPOSITORY'],
                               '--name', source['name'], '--dir', str(folder)], capture_output=True, text=True)
        if done.returncode == 0:
            return folder
        shutil.rmtree(folder, ignore_errors=True)
    raise SystemExit(f'{layer} from run {source["run"]}: {done.stderr.strip()}')


def use(sources, layers, folder):
    if not sources:
        raise SystemExit('The environments job did not finish. Its log says why.')
    began = time.monotonic()
    with ThreadPoolExecutor(4) as pool:
        folders = list(pool.map(lambda each: download(each, json.loads(sources)[each], folder / each.replace('/', '-')),
                                layers.split()))
    print(f'downloaded in {time.monotonic() - began:.0f}s')
    for each in folders:
        if (each / 'layer.json').exists():
            restore(each)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    commands = parser.add_subparsers(dest='command', required=True)
    commands.add_parser('resolve')
    each = commands.add_parser('use')
    each.add_argument('--layers', required=True)
    each.add_argument('--folder', type=Path, required=True)
    args = parser.parse_args()
    if args.command == 'use':
        use(os.environ['SOURCES'], args.layers, args.folder)
        return
    found = resolve(os.environ['FRESH'] == 'true', os.environ['OWN_BRANCH'], int(os.environ['GITHUB_RUN_ID']))
    with open(os.environ['GITHUB_OUTPUT'], 'a', encoding='utf-8') as out:
        out.write(''.join(f'{name}={value}\n' for name, value in found.items()))


if __name__ == '__main__':
    main()
