import fcntl
import hashlib
import importlib.util
import io
import json
import os
import subprocess
import sys
from pathlib import Path
import tarfile
import tempfile
import unittest
from unittest.mock import call, patch

import builder_guard as guard

spec = importlib.util.spec_from_file_location('collector', Path(__file__).with_name('reclaim-images.py'))
collector = importlib.util.module_from_spec(spec)
spec.loader.exec_module(collector)


class CollectionTests(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.root = Path(tmp.name).resolve()
        dev = patch.object(collector, 'DEV', self.root)
        dev.start()
        self.addCleanup(dev.stop)

    def test_archive_guards(self):
        folder = self.root / 'unimich-deliveries'
        folder.mkdir()
        path = folder / 'api.tar'
        tag = 'unimich-api:fixture'
        metadata = [{'RepoTags': ['docker.io/library/' + tag], 'Config': 'config'}]
        with tarfile.open(path, 'w') as out:
            for name, data in [('manifest.json', json.dumps(metadata).encode()), ('config', b'{}')]:
                info = tarfile.TarInfo(name)
                info.size = len(data)
                out.addfile(info, io.BytesIO(data))
        remote = {tag: 'sha256:' + hashlib.sha256(b'{}').hexdigest()}
        receipt = path.with_suffix('.tar.sha256')
        receipt.write_text('invalid')
        self.assertFalse(collector.archive_matches(path, remote))
        receipt.write_text(hashlib.sha256(path.read_bytes()).hexdigest() + '  api.tar\n')
        self.assertFalse(collector.archive_matches(path, {tag: 'different'}))
        self.assertTrue(collector.archive_matches(path, remote))
        keep = path.with_suffix('.tar.keep')
        keep.touch()
        self.assertEqual([], list(collector.archives()))
        keep.unlink()
        collector.reclaim_archives(collector.archives(), remote, False)
        self.assertTrue(path.exists())
        with path.open('rb'):
            collector.reclaim_archives([path], remote, True)
            self.assertTrue(path.exists())
        collector.reclaim_archives([path], remote, True)
        self.assertFalse(path.exists())
        self.assertTrue(receipt.exists())

    @patch.object(collector.shutil, 'disk_usage')
    def test_pressure_age_and_lock(self, usage):
        root = self.root / 'unimich/.cache/ios'
        session = root / 'sessions/example'
        data = session / 'device/DerivedData'
        data.mkdir(parents=True)
        (root / 'locks').mkdir()
        marker = session / '.finished'
        usage.return_value.free = 75_000_000_000
        os.utime(data, (1, 1))
        collector.reclaim_sessions(True)
        self.assertTrue(data.exists())
        marker.touch()
        collector.reclaim_sessions(True)
        self.assertTrue(data.exists())
        os.utime(marker, (1, 1))
        with (root / 'locks/session-example.lock').open('a') as lock:
            fcntl.flock(lock, fcntl.LOCK_EX)
            collector.reclaim_sessions(True)
            self.assertTrue(data.exists())
        usage.return_value.free = 90_000_000_000
        collector.reclaim_sessions(True)
        self.assertTrue(data.exists())
        usage.return_value.free = 79_000_000_000
        collector.reclaim_sessions(False)
        self.assertTrue(data.exists())
        collector.reclaim_sessions(True)
        self.assertFalse(data.exists())

    @patch.object(collector, 'release_exports')
    def test_check_even_without_transfers_or_after_failure(self, release):
        with patch.object(sys, 'argv', ['reclaim-images.py', '--apply']), \
                patch.object(collector, 'reclaim_sessions'), patch.object(collector, 'candidates', return_value=[]):
            collector.main()
            release.assert_called_once_with(True)
            with patch.object(collector, 'archives', side_effect=OSError), self.assertRaises(OSError):
                collector.main()
            self.assertEqual(release.call_count, 2)


class BuilderTests(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        disk = Path(tmp.name) / 'rootfs.ext4'
        disk.touch()
        rootfs = patch.object(guard, 'DISK', disk)
        rootfs.start()
        self.addCleanup(rootfs.stop)
        lock = patch.object(guard, 'LOCK', Path(tmp.name) / 'builder.lock')
        lock.start()
        self.addCleanup(lock.stop)

    def test_only_unlinked_exports_in_root_disk_owner(self):
        root = guard.ROOT
        disk = f'f6\0tREG\0k1\0n{guard.DISK}\0\n'
        name = f'{root}/builder/03E65457-4363-40C9-9018-96414C6FFB56/out.tar'
        item = f'f7\0tREG\0s123\0i10\0k0\0n{name}\0\n'
        files = ('p11\0\n' + item + 'p22\0\n' + disk + item + item
                 + item.replace('k0', 'k1').replace('i10', 'i11')
                 + item.replace('out.tar', 'keep.tar').replace('i10', 'i12'))
        self.assertEqual(guard.parse_exports(files), {('22', '10'): 123})
        with self.assertRaises(RuntimeError):
            guard.parse_exports(files + 'p33\0\n' + disk)
        with self.assertRaises(RuntimeError):
            guard.parse_exports('p11\0\n' + item, require_vm=True)

    @patch.object(guard, 'running', return_value=True)
    @patch.object(guard, 'busy', return_value=True)
    @patch.object(guard, 'held_exports', return_value={'file': 123})
    @patch.object(guard.subprocess, 'run')
    def test_preview_shared_lock_busy_and_changed(self, run, held, busy, running):
        guard.release_exports(False)
        self.assertFalse(guard.LOCK.exists())
        with guard.LOCK.open('a') as lock:
            fcntl.flock(lock, fcntl.LOCK_SH)
            guard.release_exports(True)
        running.assert_not_called()
        guard.release_exports(True)
        busy.assert_called_once()
        busy.return_value = False
        held.side_effect = [{'old': 1}, {'new': 1}]
        guard.release_exports(True)
        run.assert_not_called()

    @patch.object(guard.time, 'sleep')
    @patch.object(guard.shutil, 'disk_usage')
    @patch.object(guard, 'running', return_value=True)
    @patch.object(guard, 'busy', return_value=False)
    @patch.object(guard, 'held_exports')
    @patch.object(guard.subprocess, 'run')
    def test_restart_retry_and_recheck(self, run, held, busy, running, usage, sleep):
        item = {'file': 123}
        held.side_effect = [item, item, {}, {}]
        usage.return_value.free = 100
        run.side_effect = [None, subprocess.CalledProcessError(1, 'start'), None]
        guard.release_exports(True)
        guard.release_exports(True)
        self.assertEqual(run.call_args_list, [
            call(['container', 'stop', '--time', '30', 'buildkit'], check=True, timeout=60),
            call(['container', 'start', 'buildkit'], check=True, timeout=90),
            call(['container', 'start', 'buildkit'], check=True, timeout=90),
        ])
        self.assertIn(call(require_vm=True), held.call_args_list)
        run.side_effect = None
        held.side_effect = [item, item, item]
        with self.assertRaisesRegex(RuntimeError, 'exports remain'):
            guard.release_exports(True)
        held.side_effect = [item, item]
        with patch.object(os.path, 'samestat', return_value=False), self.assertRaisesRegex(RuntimeError, 'disk changed'):
            guard.release_exports(True)


if __name__ == '__main__':
    unittest.main()
