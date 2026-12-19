import argparse
import json
import tempfile
import unittest
import uuid
from pathlib import Path
from unittest.mock import patch

import submit


class Submission(unittest.TestCase):
    def test_resume_and_restore(self):
        with tempfile.TemporaryDirectory() as tmp, patch.object(submit, 'ROOT', Path(tmp)):
            root = Path(tmp)
            (root / 'site').write_text('a' * 64)
            session = str(uuid.uuid4())
            (root / 'active').write_text(session)
            pending = root / (session + '.annual')
            args = argparse.Namespace(
                catalog='/tmp/demo.lrcat', style='山水', notes='test', parent=None,
                ext='nef', edit=str(uuid.uuid4()), asset=str(uuid.uuid4()),
                settings='{"Exposure2012":0.25}', restore=None, timeout=2)

            def render(_):
                self.assertEqual(pending.read_text(), args.edit)
                pending.unlink()
                dest = root / 'annual' / args.edit
                (dest / 'done').write_text(args.edit)
                (dest / 'develop.json').write_text(json.dumps({
                    'a': [0, 255], 'name': '中文', 'ok': False}))

            with patch('submit.time.sleep', side_effect=render):
                submit.submit(args)
                submit.submit(args)
                self.assertFalse(pending.exists())
                args.settings = '{"Exposure2012":0.75}'
                with self.assertRaises(ValueError):
                    submit.submit(args)
                args.restore, args.edit = args.edit, str(uuid.uuid4())
                submit.submit(args)
                request = (root / 'annual' / args.edit / 'request').read_text()
                self.assertTrue(request.endswith(
                    't3\ns61\nt2\nn1\nn0\nn2\nn255\ns6e616d65\nse4b8ade69687\ns6f6b\nb0\n'))
                args.asset = str(uuid.uuid4())
                with self.assertRaisesRegex(ValueError, 'source mismatch'):
                    submit.submit(args)
