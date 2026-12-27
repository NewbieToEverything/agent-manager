from contextlib import redirect_stderr, redirect_stdout
from datetime import datetime, timezone
import io
import json
import os
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

import channel_parity
from checks import COULD_NOT_CHECK, FAILED, PASSED, CouldNotCheck, Failed

URLS = {channel.name: channel.url for channel in channel_parity.CHANNELS}
PULL = dict(number=514641, title='New version: YoanWai.AgentManager 0.51.0', state='open',
            html_url='https://github.com/microsoft/winget-pkgs/pull/514641',
            labels=[dict(name='Validation-Completed'), dict(name='Needs-Author-Feedback')],
            created_at='2026-12-22T20:21:07Z', updated_at='2026-12-24T09:00:00Z')


def pulls(*items, incomplete=False):
    return json.dumps(dict(total_count=len(items), incomplete_results=incomplete, items=items)).encode()


def everywhere(version):
    """What each channel answers when it offers version."""
    return {
        URLS['GitHub release']: json.dumps(dict(tag_name=f'v{version}')).encode(),
        URLS['Homebrew core']: json.dumps(dict(versions=dict(stable=version, bottle=True))).encode(),
        URLS['Homebrew tap']: f'cask "agent-manager" do\n  version "{version}"\n  sha256 "0"\nend\n'.encode(),
        URLS['AUR']: json.dumps(dict(type='multiinfo', resultcount=1,
                                     results=[dict(Version=f'{version}-1')])).encode(),
        URLS['Scoop']: json.dumps(dict(version=version, architecture={})).encode(),
        URLS['winget']: json.dumps([dict(name=version, type='dir')]).encode(),
        channel_parity.WINGET_PULLS: pulls(),
    }


class ChannelParityTests(unittest.TestCase):
    def setUp(self):
        self.answers = everywhere('0.51.0')
        self.asked = []
        sleep = patch.object(channel_parity.time, 'sleep')
        self.sleep = sleep.start()
        self.addCleanup(sleep.stop)
        fetch = patch.object(channel_parity, 'fetch', self.fetch)
        fetch.start()
        self.addCleanup(fetch.stop)
        environment = patch.dict(os.environ)
        environment.start()
        self.addCleanup(environment.stop)
        os.environ.pop('GITHUB_STEP_SUMMARY', None)

    def fetch(self, url):
        """The answer for url. A list holds one answer per try."""
        self.asked.append(url)
        answer = self.answers[url]
        if isinstance(answer, list):
            answer = answer.pop(0)
        if isinstance(answer, Exception):
            raise answer
        return answer

    def rows(self, expected=''):
        report = channel_parity.check(expected)
        return report, {row['channel']: row for row in report['channels']}

    def run_main(self, *arguments):
        output = io.StringIO()
        with redirect_stdout(output):
            status = channel_parity.main(arguments)
        return status, output.getvalue()

    def test_every_channel_on_the_release_passes(self):
        report, rows = self.rows()
        self.assertEqual(report['state'], PASSED)
        self.assertEqual(report['expected_version'], '0.51.0')
        self.assertEqual({row['version'] for row in rows.values()}, {'0.51.0'})
        self.assertEqual(self.run_main()[0], 0)
        self.sleep.assert_not_called()

    def test_a_channel_on_another_version_fails(self):
        self.answers[URLS['winget']] = json.dumps([dict(name='0.47.1')]).encode()
        self.answers[URLS['Scoop']] = json.dumps(dict(version='0.100.0')).encode()
        report, rows = self.rows()
        self.assertEqual(report['state'], FAILED)
        self.assertEqual((rows['winget']['state'], rows['winget']['detail']), (FAILED, 'behind 0.51.0'))
        self.assertEqual((rows['Scoop']['state'], rows['Scoop']['detail']), (FAILED, 'ahead of 0.51.0'))
        self.assertEqual(rows['AUR']['state'], PASSED)
        self.sleep.assert_not_called()

    def test_a_channel_without_the_package_fails(self):
        self.answers[URLS['Homebrew core']] = Failed('nothing at formulae.brew.sh')
        self.answers[URLS['AUR']] = json.dumps(dict(type='multiinfo', resultcount=0, results=[])).encode()
        self.answers[URLS['winget']] = json.dumps([dict(name='.validation')]).encode()
        report, rows = self.rows()
        self.assertEqual(report['state'], FAILED)
        for name in ('Homebrew core', 'AUR', 'winget'):
            self.assertEqual((rows[name]['state'], rows[name]['version']), (FAILED, ''), name)

    def test_trouble_that_passes_gets_a_second_try(self):
        self.answers[URLS['Scoop']] = [CouldNotCheck('timed out'), self.answers[URLS['Scoop']]]
        report, _ = self.rows()
        self.assertEqual(report['state'], PASSED)
        self.assertEqual(self.asked.count(URLS['Scoop']), 2)
        self.sleep.assert_called_once()

    def test_trouble_that_stays_is_not_green(self):
        self.answers[URLS['Scoop']] = CouldNotCheck('timed out')
        report, rows = self.rows()
        self.assertEqual(report['state'], COULD_NOT_CHECK)
        self.assertEqual((rows['Scoop']['state'], rows['Scoop']['detail']), (COULD_NOT_CHECK, 'timed out'))
        self.assertEqual(self.asked.count(URLS['Scoop']), 2)
        status, output = self.run_main()
        self.assertEqual(status, 1)
        self.assertIn('| Scoop | yoanwai/agent-manager | none | **could not check**, timed out |', output)

    def test_an_answer_without_a_version_could_not_be_checked(self):
        unusable = {'Homebrew core': b'<html>', 'Homebrew tap': b'cask', 'Scoop': b'{}', 'winget': b'\xff',
                    'AUR': json.dumps(dict(type='error', error='busy', results=[])).encode(),
                    'GitHub release': json.dumps(dict(tag_name='nightly-cf2ea403')).encode()}
        for name, answer in unusable.items():
            with self.subTest(name):
                self.answers = dict(everywhere('0.51.0'), **{URLS[name]: answer})
                _, rows = self.rows('0.51.0')
                self.assertEqual((rows[name]['state'], rows[name]['version']), (COULD_NOT_CHECK, ''))

    def test_an_unknown_release_leaves_no_channel_green(self):
        self.answers[URLS['GitHub release']] = CouldNotCheck('HTTP 503')
        report, rows = self.rows()
        self.assertEqual({row['state'] for row in rows.values()}, {COULD_NOT_CHECK})
        self.assertIn('an unknown release', channel_parity.markdown(report, datetime.now(timezone.utc)))

    def test_an_expected_version_replaces_the_latest_release(self):
        status, output = self.run_main('--json', '--expected-version', 'v0.52.0')
        report = json.loads(output)
        self.assertEqual(status, 1)
        self.assertEqual(report['expected_version'], '0.52.0')
        self.assertEqual({row['detail'] for row in report['channels']}, {'behind 0.52.0'})

    def test_an_empty_expected_version_means_the_latest_release(self):
        self.assertEqual(self.run_main('--expected-version', '')[0], 0)

    def test_an_expected_version_has_to_be_a_version(self):
        with redirect_stderr(io.StringIO()) as errors, self.assertRaises(SystemExit) as stopped:
            channel_parity.main(['--expected-version', 'nightly'])
        self.assertEqual(stopped.exception.code, 2)
        self.assertIn('is not a version', errors.getvalue())

    def test_winget_offers_its_highest_version(self):
        listing = json.dumps([dict(name=name) for name in ('0.9.0', '0.47.1', '.validation', '0.5.12')])
        self.assertEqual(channel_parity.winget_version(listing), '0.47.1')

    def test_open_winget_pull_requests_are_listed(self):
        self.answers[channel_parity.WINGET_PULLS] = pulls(dict(PULL, title='New | version'))
        report, _ = self.rows()
        text = channel_parity.markdown(report, datetime(2026, 12, 25, 10, tzinfo=timezone.utc))
        self.assertIn('| [#514641](https://github.com/microsoft/winget-pkgs/pull/514641) New \\| version | open '
                      '| Validation-Completed, Needs-Author-Feedback | 2 days ago | 1 day ago |', text)

    def test_no_open_pull_request_is_said(self):
        self.assertIn('### Open winget pull requests\n\nNone.', self.run_main()[1])

    def test_an_unread_pull_request_list_is_not_an_empty_one(self):
        for answer in (CouldNotCheck('HTTP 403'), pulls(incomplete=True)):
            with self.subTest(answer):
                self.answers[channel_parity.WINGET_PULLS] = answer
                status, output = self.run_main()
                self.assertIn('### Open winget pull requests\n\n**could not check**, ', output)
                self.assertEqual(status, 0)

    def test_the_job_summary_holds_the_table_whatever_is_printed(self):
        with tempfile.TemporaryDirectory() as directory:
            os.environ['GITHUB_STEP_SUMMARY'] = str(Path(directory) / 'summary.md')
            _, output = self.run_main('--json')
            json.loads(output)
            self.assertIn('| winget | YoanWai.AgentManager | 0.51.0 | passed |',
                          Path(os.environ['GITHUB_STEP_SUMMARY']).read_text())


if __name__ == '__main__':
    unittest.main()
