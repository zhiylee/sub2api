"""The local tagger and Release both require branch checks for the exact commit."""
import json
import os
import subprocess
import sys
import time
from urllib.parse import urlencode

from downstream_release import VERSION_RE

REPO = 'zhiylee/sub2api'
CHECKS = ('backend-ci.yml', 'security-scan.yml')


def api(path):
    return json.loads(subprocess.check_output(['gh', 'api', f'repos/{REPO}/actions/{path}']))


def latest_run(workflow, ref, sha):
    params = urlencode(dict(event='push', branch=ref, head_sha=sha, per_page=1))
    runs = api(f'workflows/{workflow}/runs?{params}')['workflow_runs']
    if not runs:
        return None
    run = runs[0]
    if (run['event'] != 'push' or run['head_branch'] != ref or run['head_sha'] != sha
            or run['head_repository']['full_name'] != REPO
            or run['path'] != f'.github/workflows/{workflow}'):
        raise ValueError(f'Unexpected {workflow} run for {ref} at {sha}')
    return run


def branch(version):
    return 'release/' + version.split('-zy.')[0]


def wait_for_runs(workflows, ref, sha):
    pending = set(workflows)
    start = time.monotonic()
    announced = set()
    while pending:
        for workflow in sorted(pending):
            run = latest_run(workflow, ref, sha)
            if not run:
                if time.monotonic() - start > 120:
                    raise RuntimeError(f'No {workflow} push run found for {ref} at {sha}')
                continue
            if run['id'] not in announced:
                print(run['html_url'], flush=True)
                announced.add(run['id'])
            if run['status'] == 'completed':
                if run['conclusion'] != 'success':
                    raise RuntimeError(f"{workflow} {run['conclusion']}: {run['html_url']}")
                pending.remove(workflow)
            elif workflow == 'backend-ci.yml':
                # A failed job can otherwise be hidden behind a long-running sibling.
                for job in api(f"runs/{run['id']}/jobs")['jobs']:
                    if job['conclusion'] in ('failure', 'timed_out'):
                        raise RuntimeError(f"{job['name']} failed: {job['html_url']}")
        if pending:
            time.sleep(12)


def wait_for_checks(version, sha):
    wait_for_runs(CHECKS, branch(version), sha)


def wait_for_release(version, sha):
    wait_for_runs(('release.yml',), 'v' + version, sha)


def candidate_run(version, sha, dry_run):
    ref = branch(version)
    runs = [latest_run(workflow, ref, sha) for workflow in CHECKS]
    for workflow, run in zip(CHECKS, runs):
        if not run or run['status'] != 'completed' or run['conclusion'] != 'success':
            if dry_run:
                return None
            raise ValueError(f'{workflow} must pass on {ref} at {sha} before publication')

    ci_id = runs[0]['id']
    artifacts = api(f'runs/{ci_id}/artifacts')['artifacts']
    names = {a['name'] for a in artifacts if not a['expired']}
    if {'release-binary-linux-amd64', 'release-binary-linux-arm64'} <= names:
        return ci_id
    # Older runs and expired artifacts can still be rebuilt from the checked SHA.
    return None


def main():
    version = os.environ['RELEASE_VERSION']
    if not VERSION_RE.fullmatch(version):
        return
    sha = os.environ['RELEASE_SHA']
    if os.environ['GITHUB_REPOSITORY'] != REPO:
        raise ValueError(f'Downstream releases must run in {REPO}')
    if os.environ['GITHUB_EVENT_NAME'] == 'push':
        head = subprocess.check_output(
            ['git', 'rev-parse', '--verify', f'refs/remotes/origin/{branch(version)}'], text=True).strip()
        if head != sha:
            raise ValueError(f'{branch(version)} no longer points to {sha}')
    ci_id = candidate_run(version, sha, os.environ['DRY_RUN'] == 'true')
    with open(os.environ['GITHUB_OUTPUT'], 'a') as out:
        print('downstream=true', file=out)
        if ci_id:
            print(f'Using verified branch artifacts from CI run {ci_id}')
            print(f'ci_run={ci_id}', file=out)
        else:
            print('No reusable archives, building from source')


if __name__ == '__main__':
    try:
        main()
    except (ValueError, subprocess.CalledProcessError) as error:
        sys.exit(str(error))
