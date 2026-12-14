"""Synthetic FastSal and YOLO Seg outputs. No model sessions or gallery access."""

import base64
import json
import unittest

import cv2
import numpy as np

import review


class ReviewTest(unittest.TestCase):
    def setUp(self):
        self.pad = np.full((640, 640, 3), 114, np.uint8)
        self.layout = (0, 0, 640, 640)
        self.heat = np.zeros((128, 128), np.float32)
        self.det = np.zeros((1, 116, 8400), np.float32)
        self.proto = np.zeros((1, 32, 160, 160), np.float32)
        self.proto[0, 0] = 1

    def box(self, i, category, box, confidence=0.75):
        self.det[0, :4, i] = box
        self.det[0, 4 + category, i] = confidence
        self.det[0, 84, i] = 1

    def analyze(self):
        result = review.analyze(self.pad, self.layout, self.heat, self.det, self.proto)
        self.assertLessEqual(len(json.dumps(result, allow_nan=False)), 30 * 1024)
        png = np.frombuffer(base64.b64decode(result["heat"], validate=True), np.uint8)
        self.preview = cv2.imdecode(png, cv2.IMREAD_UNCHANGED)
        self.assertEqual(self.preview.shape, (64, 64))
        return result

    def test_no_signal_and_missing_surround(self):
        self.box(0, 79, (320, 320, 640, 640))
        result = self.analyze()
        self.assertEqual(result["role"], "uncertain")
        self.assertEqual(result["a50"], 100)
        self.assertEqual(result["spots"], [])
        self.assertFalse(self.preview.any())
        obj = result["objects"][0]
        self.assertEqual(obj["classId"], 79)
        self.assertEqual(obj["density"], 0)
        self.assertEqual(obj["area"], 100)
        self.assertIsNone(obj["delta"])

    def test_isolated_hotspot_without_label(self):
        self.heat[40:56, 72:88] = 1
        result = self.analyze()
        self.assertEqual(result["role"], "single")
        self.assertEqual(result["picks"], [])
        self.assertEqual(result["objects"], [])
        self.assertLess(result["a50"], 2)
        self.assertEqual(len(result["spots"]), 1)
        spot = result["spots"][0]
        self.assertEqual((spot["x"], spot["y"]), (0.625, 0.375))
        self.assertGreater(spot["mass"], 90)
        self.assertEqual(self.preview[24, 40], 255)
        # 供原页面复用，分析过程不改写模型响应。
        self.assertEqual(self.heat.sum(), 256)

    def test_repeated_edges_and_broad_response(self):
        self.pad[:, ::10] = 255
        self.heat.fill(1)
        result = self.analyze()
        self.assertEqual(result["a50"], 50)
        self.assertEqual(result["vertical"], 64)
        self.assertEqual(result["role"], "overall")
        self.assertEqual(result["picks"], [])

    def test_light_bands_exclude_padding(self):
        self.layout = (0, 200, 640, 240)
        self.pad[200:280] = 255
        self.pad[280:360] = 128
        self.pad[360:440] = 0
        result = self.analyze()
        self.assertEqual(result["light"], "layered")
        self.assertEqual(result["bands"], [100, 53.6, 0])
        self.assertEqual(result["vertical"], 0)

    def test_hydrant_beats_higher_class_score_and_aliases(self):
        self.layout = (80, 0, 480, 640)
        self.pad[:, 80:560] = 0
        self.pad[240:400, 160:240] = 255
        self.heat[48:80, 21:43] = 1
        self.box(0, 10, (200, 320, 80, 160), 0.6)
        self.box(1, 7, (440, 320, 120, 120), 0.97)
        self.box(2, 10, (208, 320, 80, 160), 0.52)
        self.box(3, 12, (200, 320, 80, 160), 0.5)
        self.box(4, 0, (40, 320, 80, 160), 0.88)
        result = self.analyze()
        self.assertEqual(result["role"], "single")
        self.assertEqual(result["picks"], [1])
        self.assertEqual(result["light"], "bright")
        self.assertEqual([o["classId"] for o in result["objects"]], [7, 10])
        obj = result["objects"][1]
        self.assertEqual((obj["x"], obj["y"]), (0.25, 0.5))
        self.assertEqual(obj["delta"], 100)
        self.assertEqual(obj["area"], 4.167)
        self.assertGreater(obj["density"], 15)
        self.assertEqual(len(obj["outline"]), 4)

    def test_one_hotspot_two_independent_birds(self):
        self.pad.fill(255)
        self.pad[300:340, 276:316] = 0
        self.pad[300:340, 324:364] = 0
        self.heat[60:68, 55:73] = 1
        self.box(0, 14, (296, 320, 40, 40))
        self.box(1, 14, (344, 320, 40, 40))
        result = self.analyze()
        self.assertEqual(len(result["spots"]), 1)
        self.assertEqual(result["role"], "group")
        self.assertCountEqual(result["picks"], [0, 1])
        self.assertEqual(result["light"], "dark")

    def test_conflicting_object_and_attention(self):
        self.box(0, 29, (320, 180, 60, 60))
        self.heat[83:95, 58:70] = 1
        result = self.analyze()
        self.assertEqual(result["role"], "uncertain")
        self.assertEqual(result["objects"][0]["density"], 0)
        self.assertEqual(result["picks"], [])

        # 同一物体落在次要热区时，即使单位热度很高，主热区仍未得到解释。
        self.heat[31:41, 59:69] = 0.8
        result = self.analyze()
        self.assertGreater(result["objects"][0]["density"], 10)
        self.assertEqual(result["role"], "uncertain")

    def test_boat_and_person_compete(self):
        self.box(0, 8, (180, 320, 120, 80), 0.689)
        self.box(1, 0, (460, 320, 40, 60), 0.314)
        self.heat[50:78, 16:58] = 0.35
        self.heat[57:71, 87:97] = 1
        result = self.analyze()
        boat, person = result["objects"]
        self.assertGreater(person["density"], 4 * boat["density"])
        self.assertEqual(result["role"], "uncertain")
        self.assertEqual(result["picks"], [])

    def test_two_equal_spots_without_masks(self):
        self.heat[60:72, 32:44] = 1
        self.heat[60:72, 84:96] = 1
        result = self.analyze()
        self.assertEqual(len(result["spots"]), 2)
        self.assertEqual(result["role"], "uncertain")

    def test_mask_not_box_and_neighbor_excluded(self):
        self.pad.fill(255)
        self.pad[240:400, 240:400] = 0
        # 左右上下邻居由另一个环形掩码占据，不能当作主体的局部背景。
        self.proto[0, 0, 70:90, 70:90] = 0
        self.proto[0, 1, 70:90, 70:90] = 1
        self.pad[280:360, 280:360] = 255
        self.box(0, 14, (320, 320, 160, 160))
        self.box(1, 15, (320, 320, 160, 160))
        self.det[0, 84:86, 1] = [0, 1]
        result = self.analyze()
        outer, inner = result["objects"]
        self.assertEqual(outer["area"], 4.688)
        self.assertEqual(outer["delta"], -100)
        self.assertEqual(inner["area"], 1.562)
        self.assertIsNone(inner["delta"])

    def test_dense_scene_is_bounded(self):
        self.proto[0, 0] = 0
        for i in range(9):
            x, y = 30 + 50 * (i % 3), 30 + 50 * (i // 3)
            self.box(i, 58, (x * 4, y * 4, 160, 160))
            cv2.circle(self.proto[0, 0], (x, y), 19, 1, -1)
            self.heat[y * 4 // 5, x * 4 // 5] = 1
        result = self.analyze()
        self.assertEqual(len(result["spots"]), 5)
        self.assertEqual(len(result["objects"]), 8)
        self.assertTrue(result["truncated"])
        self.assertEqual(result["role"], "uncertain")
        for obj in result["objects"]:
            self.assertTrue(3 <= len(obj["outline"]) <= 32)
            for point in obj["outline"]:
                self.assertTrue(0 <= point["x"] <= 1 and 0 <= point["y"] <= 1)

    def test_invalid_outputs_fail_instead_of_guessing(self):
        for layout in [(0, 0, 640, 0), (1, 0, 640, 640), (-1, 0, 640, 640)]:
            with self.subTest(layout=layout), self.assertRaises(ValueError):
                review.analyze(self.pad, layout, self.heat, self.det, self.proto)
        with self.assertRaises(ValueError):
            review.analyze(
                self.pad, self.layout, self.heat, self.det[:, :56], self.proto
            )
        self.heat[0, 0] = np.nan
        with self.assertRaises(ValueError):
            self.analyze()


if __name__ == "__main__":
    unittest.main()
