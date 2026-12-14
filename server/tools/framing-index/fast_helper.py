"""Mac bulk executor. Keep transport outside the hashed inference recipe."""

import importlib.util
import io
import struct
import subprocess
import sys
from collections import deque
from concurrent.futures import ThreadPoolExecutor
from pathlib import Path

HERE = Path(__file__).resolve().parent
spec = importlib.util.spec_from_file_location("photo", HERE / "photo.py")
photo = importlib.util.module_from_spec(spec)
spec.loader.exec_module(photo)
ACK = photo.RECIPE.hex().encode() + b"\n"


def infer(frame, models):
    # 直接复用单帧协议，解码、推理和坏图处理与 NAS 保持一致。
    reply = io.BytesIO()
    photo.serve(io.BytesIO(photo.RECIPE + frame), reply, models)
    data = reply.getvalue()
    if not data.startswith(ACK) or data.count(b"\n") != 2:
        raise ValueError("invalid worker response")
    return data[len(ACK) :]


def serve(src, dst, models, workers, abort):
    if photo.read_exact(src, 32) != photo.RECIPE:
        raise ValueError("recipe mismatch")
    dst.write(ACK)
    dst.flush()

    def send(result):
        try:
            dst.write(result.result())
            dst.flush()
        except Exception:
            # 关闭读端，唤醒正在等下一张预览的主线程。
            abort()
            raise

    # 单独的写线程按提交顺序等候结果。即使调度器在等待回复也能排空尾批。
    pending = deque()
    with ThreadPoolExecutor(workers) as pool, ThreadPoolExecutor(1) as writer:
        while flag := src.read(1):
            if len(pending) >= 48:
                pending.popleft().result()
            length = photo.read_exact(src, 4)
            size = struct.unpack(">I", length)[0]
            if flag[0] > 3 or not 0 < size <= 32 << 20:
                raise ValueError("invalid frame")
            frame = flag + length + photo.read_exact(src, size)
            pending.append(writer.submit(send, pool.submit(infer, frame, models)))
        for job in pending:
            job.result()


def main():
    workers = int(sys.argv[1])
    if not 1 <= workers <= 24:
        raise ValueError("invalid concurrency")
    models = photo.sessions(HERE / "models", False)
    command = [
        "ssh",
        "-T",
        "-oBatchMode=yes",
        "-oServerAliveInterval=20",
        "-oServerAliveCountMax=3",
        "nas",
        "cd ~/.unimich-photography && ./run.sh fast mac",
    ]
    with subprocess.Popen(
        command, stdin=subprocess.PIPE, stdout=subprocess.PIPE
    ) as bridge:
        try:
            if bridge.stdout.peek(1):
                serve(bridge.stdout, bridge.stdin, models, workers, bridge.terminate)
        except Exception:
            bridge.terminate()
            raise
        finally:
            bridge.stdin.close()
        return bridge.wait()


if __name__ == "__main__":
    sys.exit(main())
