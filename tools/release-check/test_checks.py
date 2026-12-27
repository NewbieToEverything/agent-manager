import http.server
import os
from pathlib import Path
import tempfile
import threading
import unittest
from unittest.mock import patch

import checks


class Server(http.server.ThreadingHTTPServer):
    """Answers each path with the (status, headers, body) it was given, or hangs up without one."""

    def __init__(self, answers):
        super().__init__(('127.0.0.1', 0), Handler)
        self.answers = answers
        self.authorizations = []
        self.url = f'http://127.0.0.1:{self.server_port}/'
        threading.Thread(target=self.serve_forever, args=(0.01,), daemon=True).start()

    def stop(self):
        self.shutdown()
        self.server_close()


class Handler(http.server.BaseHTTPRequestHandler):
    def do_GET(self):
        self.server.authorizations.append(self.headers.get('Authorization'))
        answer = self.server.answers.get(self.path)
        if not answer:
            return
        status, headers, body = answer
        self.send_response(status)
        for name, value in headers.items():
            self.send_header(name, value)
        self.end_headers()
        self.wfile.write(body)

    def log_message(self, *arguments):
        pass


class FetchTests(unittest.TestCase):
    def serve(self, answers):
        server = Server(answers)
        self.addCleanup(server.stop)
        return server

    def test_returns_the_body(self):
        server = self.serve({'/file': (200, {}, b'content')})
        self.assertEqual(checks.fetch(server.url + 'file'), b'content')

    def test_not_found_is_an_answer(self):
        server = self.serve({'/file': (404, {}, b'')})
        with self.assertRaisesRegex(checks.Failed, 'nothing at .*/file'):
            checks.fetch(server.url + 'file')

    def test_no_usable_answer_could_not_be_checked(self):
        cut_short = (200, {'Content-Length': '100'}, b'part')
        server = self.serve({'/broken': (503, {}, b''), '/limited': (403, {}, b''), '/short': cut_short})
        for path, reason in (('broken', 'HTTP 503'), ('limited', 'HTTP 403'), ('short', 'IncompleteRead'),
                             ('hangs-up', 'closed connection')):
            with self.subTest(path), self.assertRaisesRegex(checks.CouldNotCheck, reason):
                checks.fetch(server.url + path)

    def test_a_dead_host_names_the_reason_without_markup(self):
        server = Server({})
        server.stop()
        with self.assertRaises(checks.CouldNotCheck) as raised:
            checks.fetch(server.url)
        self.assertIn('refused', str(raised.exception))
        self.assertNotIn('<', str(raised.exception))

    def test_the_token_goes_to_the_github_api_and_stops_at_a_redirect(self):
        storage = self.serve({'/file': (200, {}, b'content')})
        api = self.serve({'/file': (302, {'Location': storage.url + 'file'}, b'')})
        with patch.dict(os.environ, GH_TOKEN='secret'), patch.object(checks, 'GITHUB_API', api.url):
            self.assertEqual(checks.fetch(api.url + 'file'), b'content')
            checks.fetch(storage.url + 'file')
        self.assertEqual(api.authorizations, ['Bearer secret'])
        self.assertEqual(storage.authorizations, [None, None])


class ReportTests(unittest.TestCase):
    def test_only_all_passed_is_passed(self):
        self.assertEqual(checks.overall([checks.PASSED, checks.PASSED]), checks.PASSED)
        self.assertEqual(checks.overall([checks.PASSED, checks.COULD_NOT_CHECK]), checks.COULD_NOT_CHECK)
        self.assertEqual(checks.overall([checks.COULD_NOT_CHECK, checks.FAILED]), checks.FAILED)

    def test_a_cell_stays_one_cell(self):
        self.assertEqual(checks.table(['A', 'B'], [['one | two', 'first\nsecond']]),
                         '| A | B |\n| --- | --- |\n| one \\| two | first second |')

    def test_the_job_summary_is_added_to(self):
        with tempfile.TemporaryDirectory() as directory:
            summary = Path(directory) / 'summary.md'
            with patch.dict(os.environ, GITHUB_STEP_SUMMARY=str(summary)):
                checks.summarize('first')
                checks.summarize('second')
            self.assertEqual(summary.read_text(), 'first\nsecond\n')


if __name__ == '__main__':
    unittest.main()
