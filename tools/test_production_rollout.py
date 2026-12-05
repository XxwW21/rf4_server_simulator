import json
import os
from pathlib import Path
import sqlite3
import subprocess
import sys
import tempfile
import unittest
from unittest.mock import patch

import production_rollout as rollout


@unittest.skipUnless(os.name == 'posix' and Path('/proc/self/fd').is_dir(), 'Linux deployment')
class ProductionRolloutTest(unittest.TestCase):
    def setUp(self):
        temporary = tempfile.TemporaryDirectory()
        self.addCleanup(temporary.cleanup)
        self.base = Path(temporary.name).resolve()
        for name in rollout.BACKUP_FILES + rollout.OPTIONAL_BACKUP_FILES:
            path = self.base / name
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_text('first release', encoding='utf-8')
        database = self.base / rollout.PLAYER_DB
        database.parent.mkdir()
        with sqlite3.connect(database) as db:
            db.execute('CREATE TABLE profile (name TEXT)')
            db.execute("INSERT INTO profile VALUES ('test player')")
        ready = patch.object(rollout, 'verify_live')
        self.ready = ready.start()
        self.addCleanup(ready.stop)

    def stage(self, identity, program):
        stage = self.base / f'.release-stage.{identity}'
        stage.mkdir(mode=0o700)
        (stage / 'rollout.py').write_text(program, encoding='utf-8')
        (stage / 'rehearsal.db').write_bytes(b'temporary database')
        (stage / 'rehearsal.db-wal').write_bytes(b'temporary WAL')
        return stage

    def retained(self):
        store = self.base / '.production-rollbacks'
        return store / (store / 'current').read_text(encoding='ascii').strip()

    def test_success_removes_current_stage_and_retains_one_verified_backup(self):
        first = self.stage('23456789', """from pathlib import Path
Path('bin/gameserver').write_text('second release', encoding='utf-8')
""")
        rollout.deploy(self.base, first)
        backup_before = self.retained()
        self.assertFalse(first.exists())
        self.assertEqual((backup_before / 'bin/gameserver').read_text(), 'first release')
        pending = self.stage('abcdefgh', 'raise SystemExit(88)\n')

        second = self.stage('12345678', """import os
from pathlib import Path
assert (Path(os.environ['RF4_ROLLBACK_DIR']) / 'bin/gameserver').read_text() == 'second release'
Path('bin/gameserver').write_text('third release', encoding='utf-8')
""")
        rollout.deploy(self.base, second)
        new = self.retained()
        self.assertFalse(second.exists())
        self.assertFalse(backup_before.exists())
        self.assertTrue(pending.is_dir())
        self.assertEqual((self.base / 'bin/gameserver').read_text(), 'third release')
        self.assertEqual((new / 'bin/gameserver').read_text(), 'second release')
        with sqlite3.connect(new / rollout.PLAYER_DB) as db:
            self.assertEqual(db.execute('SELECT name FROM profile').fetchall(), [('test player',)])
        self.assertIn(rollout.PLAYER_DB, json.loads((new / 'sha256.json').read_text()))
        self.assertEqual(list(new.parent.glob('rollback-*')), [new])

    def test_failed_rollout_preserves_backup_and_rehearsal_and_reuses_snapshot(self):
        rollout.deploy(self.base, self.stage('23456789', 'pass\n'))
        previous = self.retained()
        stage = self.stage('12345678', """from pathlib import Path
Path('bin/gameserver').write_text('second release', encoding='utf-8')
raise SystemExit(5)
""")
        with self.assertRaises(subprocess.CalledProcessError):
            rollout.deploy(self.base, stage)
        self.assertEqual(self.retained(), previous)
        self.assertTrue((stage / 'rehearsal.db-wal').is_file())

        (stage / 'rollout.py').write_text('pass\n', encoding='utf-8')
        rollout.deploy(self.base, stage)
        self.assertEqual((self.retained() / 'bin/gameserver').read_text(), 'first release')

    def test_unhealthy_or_damaged_release_keeps_previous_backup(self):
        rollout.deploy(self.base, self.stage('23456789', 'pass\n'))
        previous = self.retained()
        stage = self.stage('12345678', 'pass\n')
        self.ready.side_effect = [None, RuntimeError('unhealthy')]
        with self.assertRaisesRegex(RuntimeError, 'unhealthy'):
            rollout.deploy(self.base, stage)
        self.assertEqual(self.retained(), previous)
        self.assertTrue(stage.is_dir())

        self.ready.side_effect = None
        (stage / 'rollout.py').write_text("""import os
from pathlib import Path
(Path(os.environ['RF4_ROLLBACK_DIR']) / 'bin/gameserver').write_bytes(b'damaged')
""", encoding='utf-8')
        with self.assertRaisesRegex(RuntimeError, 'rollback copy changed'):
            rollout.deploy(self.base, stage)
        self.assertEqual(self.retained(), previous)
        self.assertTrue((stage / 'rehearsal.db').exists())

    def test_cleanup_retry_does_not_rerun_rollout(self):
        stage = self.stage('12345678', """from pathlib import Path
with Path('bin/gameserver').open('a', encoding='utf-8') as exe:
    exe.write(' once')
""")
        with patch.object(rollout, 'prune_backups', side_effect=PermissionError('retention failed')):
            with self.assertRaises(PermissionError):
                rollout.deploy(self.base, stage)
        saved = self.retained()
        rollout.deploy(self.base, stage)
        self.assertEqual(self.retained(), saved)
        self.assertEqual((self.base / 'bin/gameserver').read_text(), 'first release once')
        self.assertFalse(stage.exists())

    def test_stage_symlink_is_rejected(self):
        original = self.stage('12345678', 'raise SystemExit(33)\n')
        link = self.base / '.release-stage.87654321'
        link.symlink_to(original, target_is_directory=True)
        with self.assertRaises(ValueError):
            rollout.deploy(self.base, link)
        self.assertTrue(original.is_dir())

    def test_open_stage_is_retained(self):
        stage = self.stage('12345678', 'pass\n')
        with subprocess.Popen([sys.executable, '-c', 'import time; time.sleep(20)'], cwd=stage) as worker:
            try:
                with self.assertRaisesRegex(RuntimeError, 'still uses release stage'):
                    rollout.deploy(self.base, stage)
            finally:
                worker.terminate()
        self.assertTrue((stage / 'rehearsal.db').is_file())
        self.assertFalse((self.base / '.production-rollbacks/current').exists())

    def test_command_line_stage_argument_does_not_block_cleanup(self):
        stage = self.stage('12345678', 'pass\n')
        launcher = """from pathlib import Path
import sys
import production_rollout
production_rollout.ROOT = Path(sys.argv.pop(1))
production_rollout.verify_live = lambda: None
production_rollout.main()
"""
        subprocess.run(
            [sys.executable, '-c', launcher, str(self.base), str(stage)], cwd=self.base, check=True,
            env={**os.environ, 'PYTHONPATH': str(Path(__file__).resolve().parent)},
        )
        self.assertFalse(stage.exists())
        self.assertTrue((self.retained() / rollout.PLAYER_DB).is_file())


if __name__ == '__main__':
    unittest.main()
