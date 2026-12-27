"""What the release checks share: three results, one way to fetch and one report. Python standard library only."""
import http.client
import os
import urllib.error
import urllib.request

PASSED = 'passed'
FAILED = 'failed'
COULD_NOT_CHECK = 'could_not_check'
LABELS = {PASSED: 'passed', FAILED: '**failed**', COULD_NOT_CHECK: '**could not check**'}

GITHUB_API = 'https://api.github.com/'
TIMEOUT_SECONDS = 30
RETRY_DELAY_SECONDS = 5


class Failed(Exception):
    """The release is wrong, or something it should offer is not there."""


class CouldNotCheck(Exception):
    """No usable answer came back, which says nothing about the release."""


def fetch(url):
    request = urllib.request.Request(url, headers={'User-Agent': 'agent-manager-release-check'})
    token = os.environ.get('GH_TOKEN')
    if token and url.startswith(GITHUB_API):
        # urllib repeats ordinary headers on a redirect, whichever host it leads to.
        request.add_unredirected_header('Authorization', f'Bearer {token}')
    try:
        with urllib.request.urlopen(request, timeout=TIMEOUT_SECONDS) as response:
            return response.read()
    except urllib.error.HTTPError as error:
        if error.code == 404:
            raise Failed(f'nothing at {url}') from error
        raise CouldNotCheck(f'{url}: HTTP {error.code} {error.reason}') from error
    except urllib.error.URLError as error:
        raise CouldNotCheck(f'{url}: {error.reason}') from error
    except (OSError, http.client.HTTPException) as error:
        raise CouldNotCheck(f'{url}: {str(error) or type(error).__name__}') from error


def overall(states):
    """The one state that stands for all of them: passed only when every one is."""
    return next((state for state in (FAILED, COULD_NOT_CHECK) if state in states), PASSED)


def table(header, rows):
    """A Markdown table. Pipes and line breaks are escaped so a cell stays one cell."""
    lines = [header, ['---'] * len(header), *rows]
    return '\n'.join('| ' + ' | '.join(' '.join(cell.replace('|', '\\|').split()) for cell in line) + ' |'
                     for line in lines)


def summarize(markdown):
    """Add the report to the job summary when it runs on GitHub Actions."""
    path = os.environ.get('GITHUB_STEP_SUMMARY')
    if path:
        with open(path, 'a', encoding='utf-8') as stream:
            stream.write(markdown + '\n')
