import unittest
import uuid
from annual_history import history, preferred


class AnnualHistory(unittest.TestCase):
    def setUp(self):
        source, version, edit = (str(uuid.uuid4()) for _ in range(3))
        self.meta = dict(source=source, edit=edit, notes='保留眼神光', style='对视', extension='nef')
        self.receipt = dict(source=source, edit=edit, version=version)
        self.step = dict(source=source, edit=edit, settings=dict(Exposure2012=.12, Highlights2012=-25),
                         before={}, createdAt='2026-03-26T01:00:00Z',
                         export=dict(format='JPEG', quality=.95, resize=False, colorSpace='sRGB'))

    def test_preferred(self):
        def row(ext, size):
            return dict(ext=ext, width=size, height=size, fileSizeInByte=size)
        jpg, raw, dng = row('jpg', 20), row('NEF', 8), row('dng', 24)
        self.assertIs(preferred([jpg, raw, dng]), raw)
        self.assertIs(preferred([dng, jpg, row('jpg', 10)]), dng)
        self.assertIs(preferred([jpg, row('jpg', 10)]), jpg)
        with self.assertRaises(ValueError):
            preferred([row('heic', 12)])

    def test_single_call(self):
        log = history(self.meta, self.receipt, [self.step])
        self.assertEqual([x['action'] for x in log['steps']], ['snapshotBefore','apply','snapshotAfter','export'])
        self.assertIn('曝光 0.12 EV，高光 -25', log['description'])
        self.assertIn('质量 95%', log['description'])

    def test_reframe(self):
        old = dict(self.step, edit=str(uuid.uuid4()), createdAt='2026-03-26T00:00:00Z')
        step = dict(self.step, before=old['settings'], settings=dict(old['settings'], CropLeft=.1))
        log = history(self.meta, self.receipt, [old, step])
        self.assertIn('左 10%', log['steps'][5]['text'])
        self.assertNotIn('曝光', log['steps'][5]['text'])
        with self.assertRaises(ValueError):
            history(self.meta, self.receipt, [self.step, step])

    def test_identity(self):
        for key in ('source','version','edit'):
            with self.assertRaises(ValueError):
                history(self.meta, dict(self.receipt, **{key:self.meta['source'] if key=='version' else str(uuid.uuid4())}), [self.step])
