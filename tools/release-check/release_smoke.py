#!/usr/bin/env python3
"""Check a published release or nightly the way a user meets it; Python standard library only.

Downloads the build for this machine, Linux or macOS, and checks its checksum,
its build provenance, its version, the terminal smoke and an upgrade from the
previous release. Each check is passed, failed or could_not_check, and anything
but a pass is tried once more. The exit status is 0 only when every check passed.
"""
import argparse
import hashlib
import json
import os
from pathlib import Path
import platform
import re
import shutil
import subprocess
import sys
import tarfile
import tempfile
import time

from checks import (COULD_NOT_CHECK, FAILED, GITHUB_API, LABELS, PASSED, RETRY_DELAY_SECONDS,
                    CouldNotCheck, Failed, fetch, overall, summarize, table)

REPOSITORY = 'wainmann/agent-manager'
RELEASES = f'{GITHUB_API}repos/{REPOSITORY}/releases?per_page=100'
RELEASE_TAG = re.compile(r'v\d+\.\d+\.\d+')
NIGHTLY_TAG = re.compile(r'nightly-[0-9a-f]{8}')
ARCHITECTURES = {'x86_64': 'amd64', 'aarch64': 'arm64', 'arm64': 'arm64'}
SCENARIOS = Path(__file__).resolve().parents[1] / 'e2e'
# How gh words an archive without an attestation, another signer and another
# source. Whatever else stops it says nothing about the archive.
WRONG_PROVENANCE = ('HTTP 404', 'verifying with issuer', 'expected SourceRepositoryRef')


def machine():
    return f'{platform.system().lower()}_{ARCHITECTURES[platform.machine()]}'


def build_version(tag):
    """What the build calls itself: a release tag without its v, a nightly tag as it is."""
    return tag.removeprefix('v')


def archive_in(directory, tag):
    return directory / f'agent-manager_{build_version(tag)}_{machine()}.tar.gz'


def binary_in(directory, tag):
    return directory / tag / 'agent-manager'


def download(tag, directory):
    """Put the published build in directory, once its archive matches its line in checksums.txt."""
    source = f'https://github.com/{REPOSITORY}/releases/download/{tag}/'
    archive, binary = archive_in(directory, tag), binary_in(directory, tag)
    lines = [line.split() for line in fetch(source + 'checksums.txt').decode().splitlines()]
    expected = {name: digest for digest, name in lines}.get(archive.name)
    if not expected:
        raise Failed(f'checksums.txt of {tag} does not list {archive.name}')
    content = fetch(source + archive.name)
    digest = hashlib.sha256(content).hexdigest()
    if digest != expected:
        raise Failed(f'{archive.name} has SHA-256 {digest}, and checksums.txt lists {expected}')
    archive.write_bytes(content)
    binary.parent.mkdir(exist_ok=True)
    with tarfile.open(archive) as bundle:
        try:
            binary.write_bytes(bundle.extractfile(binary.name).read())
        except KeyError as error:
            raise Failed(f'{archive.name} holds no {binary.name}') from error
    binary.chmod(0o755)
    return archive.name


def verify_provenance(tag, directory):
    workflow, ref = 'release.yml', f'refs/tags/{tag}'
    if NIGHTLY_TAG.fullmatch(tag):
        workflow, ref = 'nightly.yml', 'refs/heads/main'
    try:
        result = subprocess.run(['gh', 'attestation', 'verify', str(archive_in(directory, tag)),
                                 '--repo', REPOSITORY, '--source-ref', ref,
                                 '--signer-workflow', f'{REPOSITORY}/.github/workflows/{workflow}'],
                                text=True, capture_output=True, timeout=120)
    except (FileNotFoundError, subprocess.TimeoutExpired) as error:
        raise CouldNotCheck(f'gh attestation verify: {error}') from error
    if result.returncode:
        problem = f'gh attestation verify: {result.stderr.strip()}'
        if any(words in problem for words in WRONG_PROVENANCE):
            raise Failed(problem)
        raise CouldNotCheck(problem)
    return f'{workflow} at {ref}'


def verify_version(binary, tag, home):
    expected = f'agent-manager {build_version(tag)}'
    try:
        result = subprocess.run([str(binary), '--version'], env=dict(HOME=str(home), PATH=os.environ['PATH']),
                                text=True, capture_output=True, timeout=20)
    except (OSError, subprocess.TimeoutExpired) as error:
        raise Failed(f'--version: {error}') from error
    printed = result.stdout.strip()
    if result.returncode or printed != expected:
        raise Failed(f'--version printed {printed!r} with exit status {result.returncode}, expected {expected!r}')
    return printed


def run_scenario(script, binary, evidence, *arguments):
    """Drive the build through a terminal scenario, and report the result it recorded."""
    if not shutil.which('tmux'):
        raise CouldNotCheck('tmux is not installed')
    # The build has no use for the token that reads its provenance.
    environment = {name: value for name, value in os.environ.items() if name != 'GH_TOKEN'}
    run = subprocess.run([sys.executable, str(SCENARIOS / script), '--binary', str(binary),
                          '--artifacts', str(evidence), *arguments],
                         env=environment, text=True, capture_output=True)
    record, stderr = evidence / 'result.json', evidence / 'manager-stderr.txt'
    if not record.exists():
        raise CouldNotCheck(f'{script} left no result: {run.stderr.strip()[-300:]}')
    result = json.loads(record.read_text())
    if result['status'] != 'passed':
        problem = result.get('error') or f"cleanup left {result['cleanup_errors']}"
        output = stderr.read_text().strip().partition('\n')[0] if stderr.exists() else ''
        raise Failed(f'{problem}. The manager wrote: {output}' if output else problem)
    return f"{result['seconds']}s"


def previous_release(tag):
    """The newest stable release published before tag."""
    published = {release['tag_name']: release['published_at']
                 for release in json.loads(fetch(RELEASES)) if not release['draft']}
    earlier = [name for name, date in published.items()
               if RELEASE_TAG.fullmatch(name) and date < published.get(tag, '')]
    if not earlier:
        raise CouldNotCheck(f'found no release before {tag}, name one with --previous-tag')
    return max(earlier, key=published.get)


def upgrade(tag, previous_tag, binary, directory, evidence):
    previous_tag = previous_tag or previous_release(tag)
    download(previous_tag, directory)
    seconds = run_scenario('upgrade_scenario.py', binary, evidence,
                           '--previous-binary', str(binary_in(directory, previous_tag)))
    return f'from {previous_tag}, {seconds}'


def settle(name, check):
    """The row for one check. Anything but a pass is tried once more, and a pass on the second try says so."""
    try:
        return dict(check=name, state=PASSED, detail=check(1))
    except (Failed, CouldNotCheck) as error:
        first = error
    time.sleep(RETRY_DELAY_SECONDS)
    try:
        return dict(check=name, state=PASSED, detail=f'{check(2)}, on the second try. The first: {first}')
    except Failed as error:
        return dict(check=name, state=FAILED, detail=str(error))
    except CouldNotCheck as error:
        return dict(check=name, state=COULD_NOT_CHECK, detail=str(error))


def check_release(tag, previous_tag, local, directory, evidence):
    """A row per check. A build that did not verify as the published one never runs."""
    binary = local or binary_in(directory, tag)
    rows = [] if local else [
        settle('Download and checksum', lambda attempt: download(tag, directory)),
        settle('Provenance', lambda attempt: verify_provenance(tag, directory)),
    ]
    runs = {
        'Version': lambda attempt: verify_version(binary, tag, directory),
        'Smoke': lambda attempt: run_scenario('smoke.py', binary, evidence / f'smoke-{attempt}'),
        'Upgrade': lambda attempt: upgrade(tag, previous_tag, binary, directory, evidence / f'upgrade-{attempt}'),
    }
    if not binary.exists() or FAILED in [row['state'] for row in rows]:
        return rows + [dict(check=name, state=COULD_NOT_CHECK, detail='no verified build to run') for name in runs]
    return rows + [settle(name, check) for name, check in runs.items()]


def markdown(tag, local, rows):
    build = f'a local build of {tag}' if local else tag
    state = overall([row['state'] for row in rows])
    return '\n\n'.join([
        f'## Release smoke of {build} on {machine()}: {LABELS[state]}',
        table(['Check', 'Result'], [[row['check'], f"{LABELS[row['state']]}, {row['detail']}"] for row in rows]),
    ]) + '\n'


def tag_argument(value):
    if not RELEASE_TAG.fullmatch(value) and not NIGHTLY_TAG.fullmatch(value):
        raise argparse.ArgumentTypeError(f'{value!r} is not a tag such as v0.51.0 or nightly-cf2ea403')
    return value


def optional_tag_argument(value):
    return tag_argument(value) if value else ''


def main(arguments=None):
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument('--tag', type=tag_argument, required=True, help='release or nightly to check')
    parser.add_argument('--previous-tag', type=optional_tag_argument, default='',
                        help='release to upgrade from; empty means the last one published before the tag')
    parser.add_argument('--binary', type=Path,
                        help='local build to run in place of the published one, which skips the download and provenance')
    parser.add_argument('--artifacts', type=Path, help='new output directory (always retained)')
    args = parser.parse_args(arguments)
    evidence = (args.artifacts or Path(tempfile.gettempdir()) / f'am-release-smoke-{time.time_ns()}').resolve()
    evidence.mkdir(parents=True)
    local = args.binary.resolve() if args.binary else None
    with tempfile.TemporaryDirectory() as directory:
        rows = check_release(args.tag, args.previous_tag, local, Path(directory), evidence)
    text = markdown(args.tag, local, rows)
    summarize(text)
    print(f'{text}\nEvidence: {evidence}')
    return 0 if overall([row['state'] for row in rows]) == PASSED else 1


if __name__ == '__main__':
    raise SystemExit(main())
