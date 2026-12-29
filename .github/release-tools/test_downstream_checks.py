import unittest
from unittest.mock import patch

import downstream_checks as checks

SHA = 'a' * 40
VERSION = '0.2.29-zy.5'


def run(workflow, **overrides):
    result = dict(id=123, head_sha=SHA, event='push', head_branch='release/0.2.29',
                  head_repository=dict(full_name=checks.REPO), status='completed',
                  conclusion='success', path=f'.github/workflows/{workflow}', html_url='run-url')
    return dict(workflow_runs=[{**result, **overrides}])


class CheckTest(unittest.TestCase):
    def test_only_the_matching_successful_run_supplies_archives(self):
        runs = [run(w) for w in checks.CHECKS]
        archives = [dict(name='release-binary-linux-' + arch, expired=False) for arch in ('amd64', 'arm64')]
        with patch.object(checks, 'api', side_effect=[*runs, dict(artifacts=archives)]) as api:
            self.assertEqual(checks.candidate_run(VERSION, SHA, False), 123)
            self.assertEqual(api.call_args.args[0], 'runs/123/artifacts')
        archives[0]['expired'] = True
        with patch.object(checks, 'api', side_effect=[*runs, dict(artifacts=archives)]):
            self.assertIsNone(checks.candidate_run(VERSION, SHA, False))

    def test_missing_failed_or_running_checks_block_publication(self):
        for workflow in checks.CHECKS:
            for bad in (dict(workflow_runs=[]), run(workflow, conclusion='failure'),
                        run(workflow, status='in_progress', conclusion=None)):
                runs = [bad if w == workflow else run(w) for w in checks.CHECKS]
                with patch.object(checks, 'api', side_effect=runs), self.assertRaisesRegex(ValueError, 'must pass'):
                    checks.candidate_run(VERSION, SHA, False)
                with patch.object(checks, 'api', side_effect=runs):
                    self.assertIsNone(checks.candidate_run(VERSION, SHA, True))

    def test_wrong_source_is_rejected(self):
        for change in (dict(head_sha='b' * 40), dict(head_branch='main'), dict(event='pull_request'),
                       dict(head_repository=dict(full_name='other/sub2api')), dict(path='another.yml')):
            with patch.object(checks, 'api', return_value=run('backend-ci.yml', **change)):
                with self.assertRaisesRegex(ValueError, 'Unexpected'):
                    checks.candidate_run(VERSION, SHA, False)

    def test_tagger_stops_when_a_job_fails_before_ci_finishes(self):
        running = run('backend-ci.yml', status='in_progress', conclusion=None)
        failed = dict(jobs=[dict(name='test', conclusion='failure', html_url='job-url')])
        with patch.object(checks, 'api', side_effect=[running, failed]):
            with self.assertRaisesRegex(RuntimeError, 'test failed'):
                checks.wait_for_checks(VERSION, SHA)
