#!/usr/bin/env python3
"""Packs what an installation added to a machine, and puts it back on a clean machine of the same kind.

`snapshot` lists the files under the given folders, `pack` stores the ones added or changed since, or whole
folders given with --path, and `restore` unpacks them where they were and adds the stored PATH entries to
$GITHUB_PATH. Python 3.11+ standard library and the zstd program only.
"""
import argparse
import json
import os
import subprocess
import tarfile
import time
from collections import Counter
from pathlib import Path

WINDOWS = os.name == 'nt'
ANCHOR = Path(Path.home().anchor)
# Download caches, the checkout, and files Windows keeps open.
SKIPPED = {each.lower() for each in (
    'work', 'actions-runner', 'runners', '.npm', '.cache/uv', '.cache/pip', '.bun/install/cache', 'Library/Caches',
    'Library/Logs', 'AppData/Local/Temp', 'AppData/Local/npm-cache', 'AppData/Local/uv/cache',
    'AppData/Local/Packages', 'AppData/Local/Microsoft/Windows', 'AppData/Local/CrashDumps',
    # Store aliases such as bash.exe, which come with Windows and cannot be read.
    'AppData/Local/Microsoft/WindowsApps', '.hermes/cache/pnpm', '.hermes/cache/uv')}


def is_link(path):
    return path.is_symlink() or path.is_junction()


def walk(root):
    """Every path under root, without following links."""
    home = Path.home()
    waiting = [Path(root)]
    while waiting:
        folder = waiting.pop()
        try:
            entries = list(os.scandir(folder))
        except (PermissionError, FileNotFoundError):
            continue
        for entry in entries:
            path = Path(entry.path)
            if folder.is_relative_to(home) and (path.relative_to(home).as_posix().lower() in SKIPPED or
                                                entry.name.lower().startswith('ntuser')):
                continue
            yield path
            if entry.is_dir(follow_symlinks=False) and not entry.is_junction():
                waiting.append(path)


def state(path):
    if is_link(path):
        return os.readlink(path)
    found = path.lstat()
    # A folder changes whenever something is added to it, and that something is listed itself.
    return 'folder' if path.is_dir() else [found.st_size, found.st_mtime_ns]


def listing(roots):
    found = {}
    for root in roots:
        for path in walk(root):
            try:
                found[str(path)] = state(path)
            except (PermissionError, FileNotFoundError):
                continue
    return found


def pack(paths, out, search_path):
    out.mkdir(parents=True, exist_ok=True)
    links, unreadable, count, sizes = [], [], 0, Counter()
    with open(out / 'layer.tar.zst', 'wb') as target:
        zstd = subprocess.Popen(['zstd', '-q', '-T0', '-3'], stdin=subprocess.PIPE, stdout=target)
        with tarfile.open(fileobj=zstd.stdin, mode='w|', bufsize=1 << 20) as archive:
            for path in paths:
                # tarfile stores a Windows junction as a folder.
                if WINDOWS and is_link(path):
                    links.append([str(path), os.readlink(path), path.is_junction(), path.is_dir()])
                    continue
                try:
                    archive.add(path, arcname=path.relative_to(ANCHOR).as_posix(), recursive=False)
                    count += 1
                    if path.is_file() and not is_link(path):
                        sizes['/'.join(path.relative_to(ANCHOR).parts[:5])] += path.stat().st_size
                except (PermissionError, FileNotFoundError) as error:
                    unreadable.append(f'{path}: {error}')
        zstd.stdin.close()
        if zstd.wait():
            raise SystemExit('zstd failed')
    (out / 'layer.json').write_text(json.dumps({'path': search_path, 'links': links}), encoding='utf-8')
    for each in unreadable:
        print(f'left out {each}')
    for folder, size in sizes.most_common(15):
        print(f'{size / 1e6:6.0f} MB {folder}')
    print(f'packed {count} paths, {(out / "layer.tar.zst").stat().st_size / 1e6:.0f} MB')


def replaceable(archive):
    for member in archive:
        path = ANCHOR / member.name
        if not member.isdir() and os.path.lexists(path) and (is_link(path) or not path.is_dir()):
            if WINDOWS:
                path.chmod(0o600)
            path.unlink()
        yield member


def link(path, target, junction, folder):
    path = Path(path)
    path.parent.mkdir(parents=True, exist_ok=True)
    if os.path.lexists(path):
        path.rmdir() if path.is_dir() else path.unlink()
    if junction:
        import _winapi
        _winapi.CreateJunction(target.removeprefix('\\\\?\\'), str(path))
    else:
        path.symlink_to(target, target_is_directory=folder)


def restore_links(links, exists=os.path.exists):
    """Windows makes a junction only to a folder that is there, which can lie behind another link."""
    waiting = [each for each in links if each[2]]
    for each in links:
        if not each[2]:
            link(*each)
    while waiting:
        ready = [each for each in waiting if exists(each[1])]
        if not ready:
            raise SystemExit(f'the layer lacks what these point to: {waiting}')
        for each in ready:
            link(*each)
        waiting = [each for each in waiting if each not in ready]


def restore(layer):
    began = time.monotonic()
    stored = json.loads((layer / 'layer.json').read_text(encoding='utf-8'))
    with subprocess.Popen(['zstd', '-q', '-d', '-c', str(layer / 'layer.tar.zst')],
                          stdout=subprocess.PIPE) as zstd:
        with tarfile.open(fileobj=zstd.stdout, mode='r|', bufsize=1 << 20) as archive:
            archive.extractall(ANCHOR, members=replaceable(archive), filter='fully_trusted')
        zstd.stdout.read()
    if zstd.returncode:
        raise SystemExit('zstd failed')
    restore_links(stored['links'])
    if os.environ.get('GITHUB_PATH'):
        # The last line becomes the first entry.
        with open(os.environ['GITHUB_PATH'], 'a', encoding='utf-8') as out:
            out.write(''.join(each + '\n' for each in reversed(stored['path'])))
    print(f'restored {layer.name} in {time.monotonic() - began:.0f}s')


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    commands = parser.add_subparsers(dest='command', required=True)
    each = commands.add_parser('snapshot')
    each.add_argument('--out', type=Path, required=True)
    each.add_argument('roots', nargs='+')
    each = commands.add_parser('pack')
    each.add_argument('--since', type=Path, help='a snapshot, whose folders are compared')
    each.add_argument('--path', type=Path, action='append', default=[], help='a whole file or folder')
    each.add_argument('--search-path', action='append', default=[], help='a PATH entry the layer needs')
    each.add_argument('--search-path-file', type=Path, help='a file with one PATH entry on each line')
    each.add_argument('--out', type=Path, required=True)
    each = commands.add_parser('restore')
    each.add_argument('layers', type=Path, nargs='+')
    args = parser.parse_args()
    if args.command == 'snapshot':
        args.out.write_text(json.dumps({'roots': args.roots, 'files': listing(args.roots)}), encoding='utf-8')
    elif args.command == 'pack':
        paths = [found for path in args.path for found in [path, *(walk(path) if path.is_dir() else [])]]
        if args.since:
            before = json.loads(args.since.read_text(encoding='utf-8'))
            paths += [Path(path) for path, now in listing(before['roots']).items() if before['files'].get(path) != now]
        search_path = args.search_path
        if args.search_path_file:
            search_path = search_path + args.search_path_file.read_text(encoding='utf-8').splitlines()
        pack(paths, args.out, search_path)
    else:
        for layer in args.layers:
            restore(layer)


if __name__ == '__main__':
    main()
