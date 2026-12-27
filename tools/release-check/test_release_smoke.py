from contextlib import redirect_stderr, redirect_stdout
import hashlib
import io
import json
import os
from pathlib import Path
import subprocess
import tarfile
import tempfile
import unittest
from unittest.mock import patch

import release_smoke
from checks import COULD_NOT_CHECK, FAILED, PASSED, CouldNotCheck, Failed

DOWNLOADS = 'https://github.com/wainmann/agent-manager/releases/download/'


def archive(files):
    content = io.BytesIO()
    with tarfile.open(fileobj=content, mode='w:gz') as bundle:
        for name, text in files.items():
            member = tarfile.TarInfo(name)
            member.size = len(text)
            bundle.addfile(member, io.BytesIO(text))
    return content.getvalue()


def program(path, script):
    path.write_text('#!/bin/sh\n' + script)
    path.chmod(0o700)
    return path


class ReleaseSmokeTests(unittest.TestCase):
    def setUp(self):
        temporary = tempfile.TemporaryDirectory()
        self.addCleanup(temporary.cleanup)
        self.directory = Path(temporary.name)
        self.answers = {}
        self.offline = False
        environment = patch.dict(os.environ)
        environment.start()
        self.addCleanup(environment.stop)
        os.environ.pop('GITHUB_STEP_SUMMARY', None)
        for target, name, value in ((release_smoke, 'machine', lambda: 'linux_amd64'),
                                    (release_smoke, 'fetch', self.fetch),
                                    (release_smoke.time, 'sleep', lambda seconds: None)):
            replacement = patch.object(target, name, value)
            replacement.start()
            self.addCleanup(replacement.stop)

    def fetch(self, url):
        if self.offline:
            raise CouldNotCheck(f'{url}: no route to host')
        if url not in self.answers:
            raise Failed(f'nothing at {url}')
        return self.answers[url]

    def publish(self, tag, name, content, digest=None):
        self.answers[f'{DOWNLOADS}{tag}/{name}'] = content
        self.answers[f'{DOWNLOADS}{tag}/checksums.txt'] = (
            f'{"0" * 64}  agent-manager_other_linux_amd64.tar.gz\n'
            f'{digest or hashlib.sha256(content).hexdigest()}  {name}\n').encode()

    def test_a_published_build_is_downloaded_and_unpacked(self):
        for tag, name in (('v0.51.0', 'agent-manager_0.51.0_linux_amd64.tar.gz'),
                          ('nightly-cf2ea403', 'agent-manager_nightly-cf2ea403_linux_amd64.tar.gz')):
            with self.subTest(tag):
                self.publish(tag, name, archive({'LICENSE': b'', 'agent-manager': b'#!/bin/sh\necho ran\n'}))
                self.assertEqual(release_smoke.download(tag, self.directory), name)
                binary = release_smoke.binary_in(self.directory, tag)
                self.assertEqual(subprocess.run([binary], capture_output=True).stdout, b'ran\n')

    def test_a_build_that_is_not_the_published_one_is_not_unpacked(self):
        name = 'agent-manager_0.51.0_linux_amd64.tar.gz'
        build = archive({'agent-manager': b'build'})
        for problem, content, digest in (('has SHA-256', build, 'f' * 64), ('holds no agent-manager', archive({}), None)):
            with self.subTest(problem), self.assertRaisesRegex(Failed, problem):
                self.publish('v0.51.0', name, content, digest)
                release_smoke.download('v0.51.0', self.directory)
        with self.assertRaisesRegex(Failed, 'does not list'):
            self.publish('v0.51.0', 'agent-manager_0.51.0_darwin_arm64.tar.gz', build)
            release_smoke.download('v0.51.0', self.directory)
        self.assertFalse(release_smoke.binary_in(self.directory, 'v0.51.0').exists())

    def provenance(self, tag, code, stderr=''):
        with patch.object(release_smoke.subprocess, 'run',
                          return_value=subprocess.CompletedProcess([], code, '', stderr)) as run:
            detail = release_smoke.verify_provenance(tag, self.directory)
        return detail, ' '.join(run.call_args.args[0])

    def test_provenance_names_the_workflow_and_source_of_each_kind_of_build(self):
        detail, command = self.provenance('v0.51.0', 0)
        self.assertEqual(detail, 'release.yml at refs/tags/v0.51.0')
        self.assertIn('--source-ref refs/tags/v0.51.0 --signer-workflow '
                      'wainmann/agent-manager/.github/workflows/release.yml', command)
        detail, command = self.provenance('nightly-cf2ea403', 0)
        self.assertEqual(detail, 'nightly.yml at refs/heads/main')
        self.assertIn('--source-ref refs/heads/main --signer-workflow '
                      'wainmann/agent-manager/.github/workflows/nightly.yml', command)

    def test_only_an_answer_about_the_archive_fails_its_provenance(self):
        for error, stderr in ((Failed, 'Error: HTTP 404: Not Found (https://api.github.com/...)'),
                              (Failed, 'Error: verifying with issuer "sigstore.dev"'),
                              (Failed, 'Error: expected SourceRepositoryRef to be refs/tags/v0.51.0, got refs/tags/v0.50.0'),
                              (CouldNotCheck, 'error creating Sigstore verifier: no valid Sigstore verifiers'),
                              (CouldNotCheck, 'HTTP 401: Bad credentials')):
            with self.subTest(stderr), self.assertRaises(error):
                self.provenance('v0.51.0', 1, stderr)
        with patch.object(release_smoke.subprocess, 'run', side_effect=FileNotFoundError('gh')), \
                self.assertRaises(CouldNotCheck):
            release_smoke.verify_provenance('v0.51.0', self.directory)

    def test_the_version_has_to_be_the_tag(self):
        binary = self.directory / 'agent-manager'
        program(binary, 'echo agent-manager 0.51.0\n')
        self.assertEqual(release_smoke.verify_version(binary, 'v0.51.0', self.directory), 'agent-manager 0.51.0')
        for tag, script in (('v0.51.1', 'echo agent-manager 0.51.0\n'), ('v0.51.0', 'echo agent-manager dev\n'),
                            ('nightly-cf2ea403', 'echo agent-manager cf2ea403\n'),
                            ('v0.51.0', 'echo agent-manager 0.51.0; exit 3\n')):
            program(binary, script)
            with self.subTest(script), self.assertRaisesRegex(Failed, 'expected'):
                release_smoke.verify_version(binary, tag, self.directory)
        binary.write_bytes(b'not a program')
        with self.assertRaisesRegex(Failed, '--version: '):
            release_smoke.verify_version(binary, 'v0.51.0', self.directory)

    def test_the_version_check_leaves_the_users_profile_alone(self):
        os.environ.update(AGENT_MANAGER_CONFIG_DIR='/live/config', XDG_CONFIG_HOME='/live')
        binary = program(self.directory / 'agent-manager',
                         'echo "agent-manager 0.51.0"; env > "$HOME/seen"\n')
        release_smoke.verify_version(binary, 'v0.51.0', self.directory)
        self.assertNotIn('/live', (self.directory / 'seen').read_text())

    def scenario(self, script):
        """Run a stand-in for a terminal scenario that finds its evidence directory in evidence."""
        (self.directory / 'scenario.py').write_text(
            'import json, os, pathlib, sys\n'
            'evidence = pathlib.Path(sys.argv[sys.argv.index("--artifacts") + 1])\n'
            'evidence.mkdir()\n' + script)
        evidence = Path(tempfile.mkdtemp(dir=self.directory)) / 'evidence'
        with patch.object(release_smoke, 'SCENARIOS', self.directory), \
                patch.object(release_smoke.shutil, 'which', return_value='/usr/bin/tmux'):
            return release_smoke.run_scenario('scenario.py', Path('/build'), evidence, '--previous-binary', '/old')

    def test_a_scenario_reports_what_it_recorded(self):
        record = '(evidence / "result.json").write_text(json.dumps({}))\n'.format
        self.assertEqual(self.scenario(record('dict(status="passed", seconds=1.5)')), '1.5s')
        with self.assertRaisesRegex(Failed, '^help-open: condition not observed$'):
            self.scenario(record('dict(status="failed", error="help-open: condition not observed")'))
        with self.assertRaisesRegex(Failed, '^startup: not observed. The manager wrote: panic: boom$'):
            self.scenario('(evidence / "manager-stderr.txt").write_text("panic: boom\\n\\ngoroutine 1\\n")\n'
                          + record('dict(status="failed", error="startup: not observed")'))
        with self.assertRaisesRegex(Failed, 'cleanup left .*agentmgr'):
            self.scenario(record('dict(status="failed", cleanup_errors=["agentmgr: still up"])'))
        with self.assertRaisesRegex(CouldNotCheck, 'scenario.py left no result: .*no evidence'):
            self.scenario('sys.exit("no evidence")\n')

    def test_a_scenario_gets_both_builds_and_no_token(self):
        os.environ['GH_TOKEN'] = 'secret'
        self.scenario('assert "GH_TOKEN" not in os.environ\n'
                      'assert sys.argv[1:3] + sys.argv[5:] == ["--binary", "/build", "--previous-binary", "/old"]\n'
                      '(evidence / "result.json").write_text(json.dumps(dict(status="passed", seconds=1)))\n')

    def test_a_machine_without_tmux_checks_nothing(self):
        with patch.object(release_smoke.shutil, 'which', return_value=None), \
                self.assertRaisesRegex(CouldNotCheck, 'tmux'):
            release_smoke.run_scenario('smoke.py', Path('/build'), self.directory / 'evidence')

    def test_the_previous_release_is_the_last_stable_one_before_the_tag(self):
        def release(tag, date, draft=False):
            return dict(tag_name=tag, published_at=date, draft=draft)

        self.answers[release_smoke.RELEASES] = json.dumps([
            release('v0.52.0', None, draft=True),
            release('nightly-cf2ea403', '2026-12-23T10:00:00Z'), release('v0.51.0', '2026-12-22T20:00:00Z'),
            release('nightly-0123abcd', '2026-12-22T10:00:00Z'), release('v0.50.0', '2026-11-25T10:00:00Z'),
            release('v0.49.0', '2026-11-15T10:00:00Z')]).encode()
        for tag, previous in (('v0.51.0', 'v0.50.0'), ('nightly-cf2ea403', 'v0.51.0'),
                              ('nightly-0123abcd', 'v0.50.0')):
            self.assertEqual(release_smoke.previous_release(tag), previous)
        for tag in ('v0.49.0', 'v0.9.0'):
            with self.subTest(tag), self.assertRaisesRegex(CouldNotCheck, '--previous-tag'):
                release_smoke.previous_release(tag)

    def test_anything_but_a_pass_is_tried_once_more(self):
        def row(*outcomes):
            tries = []

            def check(attempt):
                tries.append(attempt)
                outcome = outcomes[attempt - 1]
                if isinstance(outcome, Exception):
                    raise outcome
                return outcome
            result = release_smoke.settle('Smoke', check)
            return result['state'], result['detail'], tries

        self.assertEqual(row('2s'), (PASSED, '2s', [1]))
        self.assertEqual(row(Failed('stuck'), '2s'), (PASSED, '2s, on the second try. The first: stuck', [1, 2]))
        self.assertEqual(row(Failed('stuck'), Failed('stuck again')), (FAILED, 'stuck again', [1, 2]))
        self.assertEqual(row(Failed('stuck'), CouldNotCheck('offline')), (COULD_NOT_CHECK, 'offline', [1, 2]))
        self.assertEqual(row(CouldNotCheck('offline'), Failed('stuck')), (FAILED, 'stuck', [1, 2]))

    def check_release(self, local=None, provenance=None):
        """The state of each check, with the runs of a build replaced by a record of them."""
        ran = []
        with patch.object(release_smoke, 'verify_provenance', side_effect=provenance, return_value='release.yml'), \
                patch.object(release_smoke, 'verify_version', lambda *arguments: ran.append('Version') or 'right'), \
                patch.object(release_smoke, 'run_scenario', lambda script, *arguments: ran.append(script) or '1s'):
            rows = release_smoke.check_release('v0.51.0', 'v0.50.0', local, self.directory, self.directory)
        return {row['check']: row['state'] for row in rows}, ran

    def test_a_build_runs_unless_its_verification_failed(self):
        for tag in ('v0.51.0', 'v0.50.0'):
            self.publish(tag, f'agent-manager_{tag[1:]}_linux_amd64.tar.gz', archive({'agent-manager': b'build'}))
        everything = ['Version', 'smoke.py', 'upgrade_scenario.py']
        states, ran = self.check_release()
        self.assertEqual((set(states.values()), ran), ({PASSED}, everything))
        states, ran = self.check_release(provenance=CouldNotCheck('offline'))
        self.assertEqual((states['Provenance'], states['Smoke'], ran), (COULD_NOT_CHECK, PASSED, everything))
        states, ran = self.check_release(provenance=Failed('another signer'))
        self.assertEqual((states['Provenance'], ran), (FAILED, []))
        self.assertEqual({states[name] for name in ('Version', 'Smoke', 'Upgrade')}, {COULD_NOT_CHECK})

    def test_nothing_runs_without_a_download(self):
        for self.offline, state in ((False, FAILED), (True, COULD_NOT_CHECK)):
            with self.subTest(offline=self.offline):
                states, ran = self.check_release()
                self.assertEqual(states.pop('Download and checksum'), state)
                self.assertEqual((states.pop('Provenance'), set(states.values()), ran),
                                 (PASSED, {COULD_NOT_CHECK}, []))

    def test_a_local_build_skips_only_the_download_and_provenance(self):
        self.publish('v0.50.0', 'agent-manager_0.50.0_linux_amd64.tar.gz', archive({'agent-manager': b'build'}))
        states, _ = self.check_release(local=program(self.directory / 'local', ''))
        self.assertEqual(states, {'Version': PASSED, 'Smoke': PASSED, 'Upgrade': PASSED})

    def test_the_exit_status_is_zero_only_when_everything_passed(self):
        for states, status in (((PASSED, PASSED), 0), ((PASSED, FAILED), 1), ((PASSED, COULD_NOT_CHECK), 1)):
            rows = [dict(check=f'Check {number}', state=state, detail='why') for number, state in enumerate(states)]
            os.environ['GITHUB_STEP_SUMMARY'] = str(self.directory / f'summary-{states[1]}')
            output = io.StringIO()
            with self.subTest(states), patch.object(release_smoke, 'check_release', return_value=rows), \
                    redirect_stdout(output):
                self.assertEqual(release_smoke.main(['--tag', 'v0.51.0', '--artifacts',
                                                     str(self.directory / states[1])]), status)
                self.assertIn('## Release smoke of v0.51.0 on linux_amd64: ', output.getvalue())
                self.assertIn(Path(os.environ['GITHUB_STEP_SUMMARY']).read_text().strip(), output.getvalue())

    def test_a_tag_has_to_look_like_one(self):
        for arguments in (['--tag', '../v0.51.0'], ['--tag', '0.51.0'], ['--tag', ''],
                          ['--tag', 'v0.51.0', '--previous-tag', 'latest']):
            with self.subTest(arguments), redirect_stderr(io.StringIO()), self.assertRaises(SystemExit) as stopped:
                release_smoke.main(arguments)
            self.assertEqual(stopped.exception.code, 2)


if __name__ == '__main__':
    unittest.main()
