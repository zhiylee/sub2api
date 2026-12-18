import argparse
import os
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

import ship


class ShipTest(unittest.TestCase):
    def test_numeric_revision_ignores_peeled_and_invalid_tags(self):
        refs = ['refs/tags/v1.2.3-zy.' + n for n in ('10', '10^{}', '9', '002', '11-rc')]
        self.assertEqual(ship.latest_revision('1.2.3', refs), 10)
        self.assertEqual(ship.latest_revision('1.2.4', refs), 0)

    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.addCleanup(os.chdir, Path.cwd())
        os.chdir(temp.name)
        tools = Path(temp.name) / 'bin'
        tools.mkdir()
        (tools / 'gh').write_text('#!/bin/sh\nexit 0\n')
        (tools / 'gh').chmod(0o755)
        env = patch.dict(os.environ, HOME=temp.name, PATH=str(tools) + os.pathsep + os.environ['PATH'])
        env.start()
        self.addCleanup(env.stop)
        ship.git('init', '-q')
        ship.git('config', 'user.name', 'Test')
        ship.git('config', 'user.email', 'test@example.com')
        ship.git('init', '-q', '--bare', '.git/origin.git')
        ship.git('remote', 'add', 'origin', str(Path('.git/origin.git').resolve()))
        ship.git('checkout', '-qb', 'release/1.2.3')
        ship.VERSION.parent.mkdir(parents=True)
        ship.VERSION.write_text('1.2.3\n')
        ship.DOC.write_text('- 集成分支为旧版\n保留其他信息\n本次升级信息见旧版\n')
        ship.git('add', '.')
        ship.git('commit', '-qm', 'upstream')
        ship.git('tag', 'v1.2.3')
        Path('deploy/releases').mkdir(parents=True)
        self.notes = Path('.git/notes.md')
        self.notes.write_text('- 发版流程优化')
        self.args = argparse.Namespace(publish=False, resume=False, notes=self.notes)

    def test_unknown_origin_is_rejected(self):
        with self.assertRaisesRegex(ValueError, 'origin'):
            ship.check_checkout()

    @patch.object(ship, 'check_checkout', return_value='1.2.3')
    def test_old_series_cannot_replace_latest(self, checkout):
        ship.git('push', '-q', 'origin', 'HEAD:refs/tags/v1.2.10-zy.1')
        self.args.publish = True
        with self.assertRaisesRegex(ValueError, 'newer release series'):
            ship.ship(self.args)
        self.assertEqual(ship.git('status', '--porcelain'), '')

    @patch.object(ship, 'check_checkout', return_value='1.2.3')
    @patch.object(ship, 'wait_for_release')
    @patch.object(ship, 'wait_for_checks')
    @patch.object(ship, 'lint')
    def test_only_tag_checked_commit_and_resume_without_rewriting(self, lint, checks, released, checkout):
        tag = 'v1.2.3-zy.1'
        ship.ship(self.args)
        self.assertEqual(ship.git('status', '--porcelain'), '')
        self.assertEqual(ship.git('ls-remote', 'origin'), '')
        lint.assert_not_called()
        self.args.publish = True
        lint.side_effect = ValueError('lint failed')
        with self.assertRaisesRegex(ValueError, 'lint failed'):
            ship.ship(self.args)
        self.assertEqual(ship.git('status', '--porcelain'), '')
        lint.side_effect = None
        checks.side_effect = RuntimeError('CI failed')
        with self.assertRaisesRegex(RuntimeError, 'CI failed'):
            ship.ship(self.args)
        self.assertEqual(ship.git('tag', '-l', tag), '')
        self.assertEqual(ship.git('ls-remote', '--tags', 'origin'), '')
        released.assert_not_called()
        sha = ship.git('rev-parse', 'HEAD')
        self.args.resume = True
        checks.side_effect = None
        ship.ship(self.args)
        ship.ship(self.args)
        checks.assert_called_with(tag[1:], sha)
        released.assert_called_with(tag[1:], sha)
        self.assertEqual(checks.call_count, 2)
        self.assertEqual(ship.git('rev-parse', 'HEAD'), sha)
        self.assertEqual(ship.git('rev-parse', tag + '^{commit}'), sha)
        self.assertIn('## 主要变化', ship.git('tag', '-l', '--format=%(contents:body)', tag))
        self.assertIn('保留其他信息', ship.DOC.read_text())
