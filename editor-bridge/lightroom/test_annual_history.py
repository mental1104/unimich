from copy import deepcopy
import unittest
import uuid
from annual_history import history, preferred, settings_text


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

    def test_mask_history(self):
        radial = dict(What='Mask/CircularGradient', Left=-.123456789, Top=0, Right=.8, Bottom=1.1,
                      Feather=45, Angle=0, Flipped=True, MaskID='internal')
        linear = dict(What='Mask/Gradient', FullX=.4, FullY=0, ZeroX=.6, ZeroY=.37)
        groups = [dict(CorrectionName='人物', CorrectionMasks=[radial], CorrectionAmount=1,
                       LocalExposure2012=.32, LocalTemperature=.19, LocalShadows2012=0,
                       LocalCurveRefineSaturation=100),
                  dict(CorrectionName='远山', CorrectionMasks=[linear], LocalHighlights2012=-.24,
                       LocalExposure2012=-.1, LocalDehaze=.15)]
        self.step['settings'].update(EnableMaskGroupBasedCorrections=True, MaskGroupBasedCorrections=groups)
        original = deepcopy(self.step['settings'])
        log = history(self.meta, self.receipt, [self.step])
        self.assertEqual(log['steps'][1]['settings'], original)
        text = log['description']
        self.assertIn('局部蒙版 开', text)
        self.assertIn('「人物」径向渐变（左 -0.123456789、上 0、右 0.8、下 1.1、角度 0、翻转 开、羽化 45）', text)
        self.assertIn('局部曝光 0.32、局部色温 0.19、局部曲线饱和度微调 100', text)
        self.assertIn('「远山」线性渐变（全效 X 0.4、全效 Y 0、零效 X 0.6、零效 Y 0.37）', text)
        self.assertIn('局部高光 -0.24、局部曝光 -0.1、局部去朦胧 0.15', text)
        self.assertEqual(text.count(' EV'), 1)
        self.assertNotIn('局部阴影', text)
        self.assertNotIn('internal', text)

    def test_mask_groups(self):
        self.assertEqual(settings_text(dict(MaskGroupBasedCorrections=[])), '无蒙版组')
        mask = dict(What='Mask/Gradient', FullX=0, FullY=1, ZeroX=1, ZeroY=0)
        group = dict(CorrectionActive=False, CorrectionMasks=[mask, dict(mask, MaskInverted=True)],
                     LocalFutureField=.001)
        text = settings_text(dict(MaskGroupBasedCorrections=[group]))
        self.assertEqual(text.count('线性渐变'), 2)
        self.assertIn('已反相', text)
        self.assertIn('已停用', text)
        self.assertIn('LocalFutureField 0.001', text)
        with self.assertRaises(ValueError):
            settings_text(dict(MaskGroupBasedCorrections=[dict(group, LocalExposure2012=float('nan'))]))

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


class VerifiedPair(unittest.TestCase):
    def setUp(self):
        from annual_history import verified_pair
        self.check = verified_pair
        self.a = (dict(committedAt='now', same_stack=True, source_deleted=None, editor='lightroom', stackId='stack',
                       digest='one', id='a', assetId='raw', note='LR e1 natural'),
                  dict(source='raw', edit='e1', version='a', digest='one', style='自然',
                       steps=[dict(action='export', edit='e1')]))
        self.b = (dict(self.a[0], id='b', digest='two', note='LR e2 film'),
                  dict(self.a[1], edit='e2', version='b', digest='two', style='胶片',
                       steps=[*self.a[1]['steps'], dict(action='export', edit='e2')]))

    def test_pair(self):
        self.assertEqual(self.check(self.a, self.b, 'e1')['art'], 'b')
        self.assertEqual(self.check(self.a, self.b, 'e2')['natural'], 'a')

    def test_invalid(self):
        for key, value in [('stackId', 'other'), ('assetId', 'other'), ('same_stack', False),
                           ('source_deleted', '2026-03-01'), ('editor', 'other'), ('note', 'LR other test'), ('committedAt', None)]:
            with self.subTest(key=key), self.assertRaises(ValueError):
                self.check(self.a, (dict(self.b[0], **{key: value}), self.b[1]), 'e1')
        with self.assertRaises(ValueError):
            self.check(self.a, self.b, 'unknown')
        with self.assertRaises(ValueError):
            self.check(self.a, (dict(self.b[0], digest='one'), dict(self.b[1], digest='one')), 'e1')
        with self.assertRaises(ValueError):
            self.check(self.a, (self.b[0], dict(self.b[1], steps=self.b[1]['steps'][1:])), 'e1')

    def test_tone_labels(self):
        self.assertEqual(settings_text(dict(Temperature=6200, GrainAmount=21, ColorGradeMidtoneSat=12)),
                         '色温 6200，颗粒数量 21，中间调饱和度 12')
