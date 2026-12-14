import io
import struct
import threading
import unittest
from unittest.mock import patch

import fast_helper as worker


def frame(n):
    return struct.pack(">BIB", 0, 1, n)


class FastHelperTest(unittest.TestCase):
    def test_order_and_drain(self):
        ready = threading.Event()

        def infer(data, models):
            if data[-1] == 0:
                self.assertTrue(ready.wait(3))
            elif data[-1] == 1:
                ready.set()
            return data[-1:]

        source = worker.photo.RECIPE + b"".join(frame(i) for i in range(105))
        output = io.BytesIO()
        with patch.object(worker, "infer", infer):
            worker.serve(io.BytesIO(source), output, {}, 4, self.fail)
        self.assertEqual(output.getvalue(), worker.ACK + bytes(range(105)))

    def test_worker_failure_aborts(self):
        aborted = threading.Event()
        with (
            patch.object(worker, "infer", side_effect=RuntimeError),
            self.assertRaises(RuntimeError),
        ):
            worker.serve(
                io.BytesIO(worker.photo.RECIPE + frame(1)),
                io.BytesIO(),
                {},
                1,
                aborted.set,
            )
        self.assertTrue(aborted.is_set())

    def test_bad_preview(self):
        self.assertEqual(worker.infer(frame(1), {}), b'{"error":"invalid preview"}\n')

    def test_recipe_and_size(self):
        for source in (
            bytes(32),
            worker.photo.RECIPE + struct.pack(">BI", 0, 33 << 20),
        ):
            with self.assertRaises(ValueError):
                worker.serve(io.BytesIO(source), io.BytesIO(), {}, 1, self.fail)
