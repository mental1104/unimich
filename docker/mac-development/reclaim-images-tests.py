import fcntl
import hashlib
import importlib.util
import io
import json
import os
from pathlib import Path
import tarfile
import tempfile
import unittest
from unittest.mock import patch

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


if __name__ == '__main__':
    unittest.main()
