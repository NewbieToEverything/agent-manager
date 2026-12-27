#!/usr/bin/env python3
"""Check that every install channel offers the latest release; Python standard library only.

Each channel is passed, failed (another version, or no package) or could_not_check
(no usable answer, twice). The exit status is 0 only when every channel passed.
"""
import argparse
import collections
from concurrent.futures import ThreadPoolExecutor
from datetime import datetime, timezone
import json
import re
import time
from urllib.parse import urlencode

from checks import (COULD_NOT_CHECK, FAILED, GITHUB_API, LABELS, PASSED, RETRY_DELAY_SECONDS,
                    CouldNotCheck, Failed, fetch, overall, summarize, table)

VERSION = re.compile(r'\d+\.\d+\.\d+')
WINGET_PACKAGE = 'YoanWai.AgentManager'
WINGET_PULLS = GITHUB_API + 'search/issues?' + urlencode(
    {'q': f'repo:microsoft/winget-pkgs is:pr is:open in:title {WINGET_PACKAGE}', 'per_page': 100})

Channel = collections.namedtuple('Channel', 'name package url parse')


def numbers(version):
    return tuple(int(part) for part in version.split('.'))


def cask_version(text):
    return re.search(r'^\s*version "([^"]+)"', text, re.MULTILINE).group(1)


def aur_version(text):
    answer = json.loads(text)
    if answer['type'] == 'error':
        raise CouldNotCheck(f"the AUR answered {answer['error']}")
    if not answer['results']:
        raise Failed('the AUR has no such package')
    return answer['results'][0]['Version'].partition('-')[0]


def winget_version(text):
    versions = [entry['name'] for entry in json.loads(text) if VERSION.fullmatch(entry['name'])]
    if not versions:
        raise Failed('winget lists no version')
    return max(versions, key=numbers)


# The first channel is the release the others are compared with.
CHANNELS = (
    Channel('GitHub release', 'wainmann/agent-manager',
            GITHUB_API + 'repos/wainmann/agent-manager/releases/latest',
            lambda text: json.loads(text)['tag_name'].removeprefix('v')),
    Channel('Homebrew core', 'agent-manager',
            'https://formulae.brew.sh/api/formula/agent-manager.json',
            lambda text: json.loads(text)['versions']['stable']),
    Channel('Homebrew tap', 'yoanwai/tap/agent-manager',
            'https://raw.githubusercontent.com/YoanWai/homebrew-tap/main/Casks/agent-manager.rb',
            cask_version),
    Channel('AUR', 'agent-manager-bin',
            'https://aur.archlinux.org/rpc/v5/info?arg[]=agent-manager-bin',
            aur_version),
    Channel('Scoop', 'yoanwai/agent-manager',
            'https://raw.githubusercontent.com/YoanWai/scoop-bucket/main/bucket/agent-manager.json',
            lambda text: json.loads(text)['version']),
    Channel('winget', WINGET_PACKAGE,
            GITHUB_API + 'repos/microsoft/winget-pkgs/contents/manifests/y/YoanWai/AgentManager',
            winget_version),
)


def read(url, parse):
    """What parse makes of the answer at url, asked for once more when none was usable."""
    try:
        return read_once(url, parse)
    except CouldNotCheck:
        time.sleep(RETRY_DELAY_SECONDS)
        return read_once(url, parse)


def read_once(url, parse):
    answer = fetch(url)
    try:
        return parse(answer.decode())
    except (AttributeError, LookupError, TypeError, ValueError) as error:
        raise CouldNotCheck(f'{url} gave an unexpected answer, {type(error).__name__} {error}') from error


def observe(channel):
    """The channel's row before it is compared: the version it offers, or why there is none."""
    row = dict(channel=channel.name, package=channel.package, version='', state=PASSED, detail='')
    try:
        version = read(channel.url, channel.parse)
        if not VERSION.fullmatch(version):
            raise CouldNotCheck(f'{version!r} is not a version')
        row['version'] = version
    except Failed as error:
        row.update(state=FAILED, detail=str(error))
    except CouldNotCheck as error:
        row.update(state=COULD_NOT_CHECK, detail=str(error))
    return row


def compare(row, expected):
    if not row['version'] or row['version'] == expected:
        return row
    if not expected:
        return dict(row, state=COULD_NOT_CHECK, detail='no release version to compare with')
    order = 'behind' if numbers(row['version']) < numbers(expected) else 'ahead of'
    return dict(row, state=FAILED, detail=f'{order} {expected}')


def open_pulls(text):
    answer = json.loads(text)
    if answer['incomplete_results']:
        raise CouldNotCheck('GitHub returned only part of the search')
    return [dict(number=item['number'], title=item['title'], url=item['html_url'], state=item['state'],
                 labels=[label['name'] for label in item['labels']],
                 created_at=item['created_at'], updated_at=item['updated_at'])
            for item in answer['items']]


def winget_pulls():
    """The open winget pull requests, which say why winget is behind."""
    try:
        return dict(pull_requests=read(WINGET_PULLS, open_pulls), problem='')
    except (Failed, CouldNotCheck) as error:
        return dict(pull_requests=[], problem=str(error))


def check(expected=''):
    with ThreadPoolExecutor() as pool:
        pulls = pool.submit(winget_pulls)
        rows = list(pool.map(observe, CHANNELS))
    expected = expected or rows[0]['version']
    rows = [compare(row, expected) for row in rows]
    return dict(state=overall([row['state'] for row in rows]), expected_version=expected,
                channels=rows, winget=pulls.result())


def age(stamp, now):
    days = (now - datetime.fromisoformat(stamp.replace('Z', '+00:00'))).days
    return {0: 'under a day ago', 1: '1 day ago'}.get(days, f'{days} days ago')


def markdown(report, now):
    channels = [[row['channel'], row['package'], row['version'] or 'none',
                 LABELS[row['state']] + (f", {row['detail']}" if row['detail'] else '')]
                for row in report['channels']]
    pulls = [[f"[#{pull['number']}]({pull['url']}) {pull['title']}", pull['state'], ', '.join(pull['labels']),
              age(pull['created_at'], now), age(pull['updated_at'], now)]
             for pull in report['winget']['pull_requests']]
    if report['winget']['problem']:
        winget = f"{LABELS[COULD_NOT_CHECK]}, {report['winget']['problem']}"
    elif pulls:
        winget = table(['Pull request', 'State', 'Labels', 'Opened', 'Updated'], pulls)
    else:
        winget = 'None.'
    return '\n\n'.join([
        f"## Channel parity with {report['expected_version'] or 'an unknown release'}: {LABELS[report['state']]}",
        table(['Channel', 'Package', 'Version', 'Result'], channels),
        '### Open winget pull requests',
        winget]) + '\n'


def version_argument(value):
    version = value.strip().removeprefix('v')
    if version and not VERSION.fullmatch(version):
        raise argparse.ArgumentTypeError(f'{value!r} is not a version such as 0.51.0')
    return version


def main(arguments=None):
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument('--expected-version', type=version_argument, default='',
                        help='version every channel should offer; empty means the latest GitHub release')
    parser.add_argument('--json', action='store_true', help='print JSON instead of Markdown')
    args = parser.parse_args(arguments)
    report = check(args.expected_version)
    text = markdown(report, datetime.now(timezone.utc))
    summarize(text)
    print(json.dumps(report, indent=2) if args.json else text)
    return 0 if report['state'] == PASSED else 1


if __name__ == '__main__':
    raise SystemExit(main())
