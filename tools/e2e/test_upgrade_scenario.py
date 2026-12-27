from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

import upgrade_scenario


class InstallTests(unittest.TestCase):
    def test_a_running_program_keeps_the_file_it_started_from(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            previous, binary, installed = root / 'previous', root / 'binary', root / 'agent-manager'
            previous.write_text('previous')
            binary.write_text('newer')
            upgrade_scenario.install(previous, installed)
            with installed.open() as running:
                upgrade_scenario.install(binary, installed)
                self.assertEqual(running.read(), 'previous')
            self.assertEqual(installed.read_text(), 'newer')


class Sandbox:
    """Every awaited frame shows up, and the managed sessions are the given ones in turn."""

    def __init__(self, home, sessions):
        self.home = self.artifacts = home
        self.sessions = iter(sessions)
        self.steps = []

    def start_manager(self, session, cwd, binary):
        self.steps.append(f'start {Path(binary).read_text()}')

    def wait_manager_exit(self, target, name):
        (self.artifacts / 'manager-exit-code.txt').write_text('0\n')

    def frame(self, name, present, absent=''):
        self.steps.append(name)
        return 'terminal-1f61'

    def wait(self, name, observe, predicate):
        self.steps.append(name)
        return observe()

    def key(self, key):
        pass

    def tmux(self, *arguments, socket='', check=True):
        class Result:
            stdout = next(self.sessions) + '\n' if arguments[0] == 'list-panes' else ''
        return Result()


class UpgradeTests(unittest.TestCase):
    def upgrade(self, sessions):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            (root / 'previous').write_text('previous')
            (root / 'newer').write_text('newer')
            sandbox = Sandbox(root, sessions)
            with patch.object(upgrade_scenario, 'open_list',
                              lambda sandbox, cwd, binary: sandbox.start_manager('smoke', cwd, binary)):
                upgrade_scenario.upgrade(sandbox, root / 'previous', root / 'newer', root / 'agent-manager')
            return sandbox.steps

    def test_the_session_of_the_previous_release_is_used_by_the_newer_one(self):
        self.assertEqual(self.upgrade(['am_f1 %0 41', 'am_f1 %0 41']), [
            'start previous', 'previous-terminal', 'previous-session',
            'start newer', 'updated', 'terminal-kept', 'terminal-focused', 'same-shell', 'terminal-left'])

    def test_a_lost_or_replaced_session_fails(self):
        for after in ('', 'am_f1 %0 57'):
            with self.subTest(after), self.assertRaisesRegex(AssertionError, 'before the upgrade'):
                self.upgrade(['am_f1 %0 41', after])


if __name__ == '__main__':
    unittest.main()
