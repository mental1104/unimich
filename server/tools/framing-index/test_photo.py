import io
import struct
import unittest
from pathlib import Path
from tempfile import TemporaryDirectory

import numpy as np

import photo


class PhotoTest(unittest.TestCase):
    def test_immutable_recipe(self):
        with TemporaryDirectory() as folder:
            path = Path(folder)
            (path / "pose.onnx").write_bytes(b"invalid")
            with self.assertRaises(ValueError):
                photo.sessions(path, False)
        with self.assertRaises(ValueError):
            photo.serve(io.BytesIO(b"x" * 32), io.BytesIO(), {})

    def test_frame_boundaries(self):
        data = photo.RECIPE + struct.pack(">BI", 1, 3) + b"bad"
        output = io.BytesIO()
        photo.serve(io.BytesIO(data), output, {})
        self.assertEqual(
            output.getvalue().splitlines(),
            [photo.RECIPE.hex().encode(), b'{"error":"invalid preview"}'],
        )
        with self.assertRaises(EOFError):
            photo.serve(io.BytesIO(data[:-1]), io.BytesIO(), {})

    def test_snow(self):
        scene = np.full((180, 240, 3), [70, 135, 210], dtype=np.uint8)
        self.assertIsNone(photo.peak(scene))
        for x in range(240):
            y = 40 + abs(x - 120) // 2
            scene[y:, x] = 225 if x % 4 else 80
        peak = photo.peak(scene)
        self.assertIsNotNone(peak)
        self.assertAlmostEqual(peak["x"], 0.5, delta=0.02)

    def test_no_hotspot(self):
        self.assertIsNone(photo.hotspot(np.zeros((128, 128), dtype=np.float32)))

    def test_large_jpeg_reduction(self):
        data = io.BytesIO()
        photo.Image.new("RGB", (340, 11200)).save(data, format="JPEG")
        frame, w, h = photo.decode(data.getvalue())
        self.assertEqual((w, h), (340, 11200))
        self.assertEqual(frame.shape, (2800, 85, 3))

    def test_extra_long_preview_keeps_geometry_and_fits_worker(self):
        for shape in ((160, 40000), (40000, 160)):
            with self.subTest(shape=shape):
                data = io.BytesIO()
                photo.Image.new("RGB", shape).save(data, format="JPEG")
                frame, w, h = photo.decode(data.getvalue())
                self.assertEqual((w, h), shape)
                self.assertEqual(max(frame.shape[:2]), 4096)
                self.assertLessEqual(abs(min(frame.shape[:2]) - 4096 / 250), 1)

    def test_other_formats_rejected(self):
        data = io.BytesIO()
        photo.Image.new("RGB", (30, 20)).save(data, format="PNG")
        with self.assertRaises(ValueError):
            photo.decode(data.getvalue())
