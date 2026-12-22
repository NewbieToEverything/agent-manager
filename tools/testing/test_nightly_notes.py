import json
from pathlib import Path
import re
import subprocess
import unittest


ROOT = Path(__file__).resolve().parents[2]
FIXTURE = Path(__file__).resolve().parent / 'testdata' / 'nightly-releases.json'


class NightlyNotesTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        workflow = (ROOT / '.github/workflows/nightly.yml').read_text()
        cls.previous = re.search(
            r"previous=\$\(jq -r '([^']*)' \"\$RUNNER_TEMP/releases.json\"\)",
            workflow, re.DOTALL).group(1)
        cls.expired = re.search(
            r"jq -r '([^']*)' \\\n            \"\$RUNNER_TEMP/releases.json\" > \"\$RUNNER_TEMP/expired-nightlies.txt\"",
            workflow, re.DOTALL).group(1)

    def select(self, expression, releases):
        result = subprocess.run(['jq', '-r', expression], input=json.dumps(releases),
                                text=True, capture_output=True, check=True)
        return result.stdout.splitlines()

    def test_previous_ignores_human_authored_lookalike(self):
        releases = json.loads(FIXTURE.read_text())
        self.assertEqual(self.select(self.previous, releases), ['nightly-11111111'])

    def test_previous_equal_timestamps_use_id_then_tag(self):
        accepted = json.loads(FIXTURE.read_text())[0][0]
        for releases in (
                [dict(accepted, id=1, tag_name='nightly-ffffffff'),
                 dict(accepted, id=2, tag_name='nightly-00000000')],
                [dict(accepted, id=2, tag_name='nightly-11111111'),
                 dict(accepted, id=2, tag_name='nightly-22222222')]):
            for ordered in (releases, releases[::-1]):
                with self.subTest(releases=ordered):
                    self.assertEqual(self.select(self.previous, [ordered]),
                                     [releases[1]['tag_name']])

    def test_retention_equal_timestamps_use_id_then_tag(self):
        accepted = json.loads(FIXTURE.read_text())[0][0]
        releases = [dict(accepted, id=number, tag_name=f'nightly-{number:08x}')
                    for number in range(1, 8)]
        releases.append(dict(accepted, id=1, tag_name='nightly-ffffffff'))
        for ordered in (releases, releases[::-1]):
            with self.subTest(releases=ordered):
                self.assertEqual(self.select(self.expired, [ordered]),
                                 ['nightly-00000002', 'nightly-ffffffff', 'nightly-00000001'])


if __name__ == '__main__':
    unittest.main()
