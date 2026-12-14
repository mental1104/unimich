"""Single photography DAG inference worker. No catalog or credentials in the model process."""

import argparse
import hashlib
import importlib.util
import io
import json
import struct
import subprocess
import sys
from pathlib import Path

import cv2
import numpy as np
import onnxruntime as ort
from PIL import Image

WEIGHTS = {
    "pose": "04f6d2416266f2aba6c5ba8b26de33ed9eba3279f972ac02e33f9f1366547586",
    "seg": "cb1e689c548b3fa019691c9c1762f38a76276981ce75d31f6c5aae396dbff78b",
    "cocoA": "af40e15afafee316c858d54897b9d12d37f7074661ae9cbff2a6b8971cf5c45e",
}
# -I 模式不搜索当前目录。调度端及辅助机校验整个推理配方。
review_path = Path(__file__).with_name("review.py")
spec = importlib.util.spec_from_file_location("review", review_path)
review = importlib.util.module_from_spec(spec)
spec.loader.exec_module(review)
RECIPE = hashlib.sha256(Path(__file__).read_bytes() + review_path.read_bytes()).digest()
cv2.setNumThreads(1)


def sessions(directory, cuda):
    paths = {k: directory / (k + ".onnx") for k in WEIGHTS}
    for name, path in paths.items():
        if hashlib.sha256(path.read_bytes()).hexdigest() != WEIGHTS[name]:
            raise ValueError("unexpected weights: " + name)
    providers = ["CPUExecutionProvider"]
    if cuda:
        if "CUDAExecutionProvider" not in ort.get_available_providers():
            raise RuntimeError("CUDA unavailable")
        providers.insert(0, "CUDAExecutionProvider")
    options = ort.SessionOptions()
    options.enable_cpu_mem_arena = False
    options.inter_op_num_threads = options.intra_op_num_threads = 1
    models = {}
    for k, path in paths.items():
        session = ort.InferenceSession(
            str(path), sess_options=options, providers=providers
        )
        if session.get_providers()[0] != providers[0]:
            raise RuntimeError("unexpected execution provider")
        session.disable_fallback()
        models[k] = session
    return models


# 复用同一张 RGB 预览，峰顶、视觉注意力和人物分别保留来源。
def peak(im):
    h, w = im.shape[:2]
    scale = min(1, 280 / max(h, w))
    h, w = round(h * scale), round(w * scale)
    if min(w, h) < 72:
        return None
    rgb = cv2.resize(im, (w, h), interpolation=cv2.INTER_AREA).astype(np.int16)
    lo, hi = rgb.min(2), rgb.max(2)
    r, g, b = rgb.transpose(2, 0, 1)
    sky = ((b > 70) & (b >= r) & (b >= g - 8)) | ((lo > 110) & (hi - lo < 65))
    contrast = np.max(np.abs(np.diff(rgb, axis=0)), axis=2)
    texture = np.max(np.abs(np.diff(rgb, axis=1)), axis=2) > 22
    height = h // 10
    edges = contrast >= 20
    edges[:3] = False
    edges[3:] &= sky[1:-3]
    edges[h * 3 // 4 :] = False
    line = np.where(edges.any(0), edges.argmax(0) + 1, h)
    span = max(10, min(w // 7, h // 5))
    best = None
    for x in range(span, w - span):
        y = int(line[x])
        if y == h or y < max(3, h // 24):
            continue
        window = line[x - span : x + span + 1]
        if window.min() < y or window.max() >= h:
            continue
        relief = int(min(window[0], window[-1])) - y
        if relief < max(5, h // 25) or (
            np.abs(np.diff(window)) > max(4, int(np.ceil(3.5 * h / w)))
        ).sum() > max(1, span // 14):
            continue
        cols = np.arange(x - span, x + span + 1)[:, None]
        rows = window[:, None] + np.arange(1, height + 1)
        snow = ((lo[rows, cols] > 145) & ((hi - lo)[rows, cols] < 64)).mean()
        if (
            snow < 0.2
            or (hi[rows, cols] < 145).mean() < 0.05
            or texture[rows, np.minimum(cols, w - 2)].mean() < 1 / 32
        ):
            continue
        score = 0.5 + min(0.25, relief * 2 / h) + min(0.15, snow * 0.25)
        if not best or score > best["confidence"]:
            best = {
                "kind": "peak",
                "x": (x + 0.5) / w,
                "y": (y + 0.5) / h,
                "confidence": score,
            }
    if best:
        return best
    return secondary_peak(rgb, lo, hi)


def secondary_peak(rgb, lo, hi):
    # 薄云会在真实天际线上方形成假边缘。寻找上侧平滑、下侧有雪与纹理的过渡。
    h, w = lo.shape
    depth = max(7, h // 9)
    yy = np.arange(max(7, h // 25), h * 3 // 4)
    sky = rgb[yy - 3, :-1]
    r, g, b = sky.transpose(2, 0, 1)
    pale = (lo[yy - 3, :-1] > 110) & ((hi - lo)[yy - 3, :-1] < 74)
    valid = ((b > 70) & (b >= r) & (b >= g - 8)) | pale
    valid &= np.max(np.abs(sky - rgb[yy + 1, :-1]), 2) >= 20
    valid &= np.max(np.abs(sky - rgb[yy - 6, :-1]), 2) < 18
    valid &= np.max(np.abs(sky - rgb[yy - 3, 1:]), 2) < 20

    def count(mask):
        total = np.cumsum(mask, axis=0)
        return total[yy + depth] - total[yy]

    snow = count(((lo > 145) & (hi - lo < 65))[:, :-1])
    texture = count(np.max(np.abs(np.diff(rgb, axis=1)), axis=2) > 12)
    slope = np.zeros_like(valid)
    slope[:, 3:-2] = np.max(np.abs(rgb[yy + 1, 6:] - rgb[yy + 1, :-6]), 2) > 35
    valid &= (snow * 5 >= depth) & ((texture >= 2) | slope)
    raw = np.where(valid.any(0), yy[valid.argmax(0)], h)
    line = np.full(w, h)
    for x in range(w):
        local = raw[max(0, x - 3) : x + 4]
        heights = np.sort(local[local < h])
        if len(heights) >= 3:
            line[x] = heights[len(heights) // 2]
    best = None
    for span in (max(10, w // 10), w // 5):
        for x in range(span, w - span):
            y = line[x]
            window = line[x - span : x + span + 1]
            left, right = window[0], window[-1]
            if (
                max(left, right) == h
                or min(left, right) - y < max(5, h // 26)
                or window.min() < y - 1
            ):
                continue
            present = window < h
            heights = window[present]
            if len(heights) * 10 < 7 * len(window) or (
                np.abs(np.diff(heights)) > max(4, h // 35)
            ).sum() > max(1, span // 12):
                continue
            if line[x - span // 2] >= left - 1 or line[x + span // 2] >= right - 1:
                continue
            mid = window[4:-4]
            irregular = (np.abs(window[:-8] + window[8:] - 2 * mid) >= 2) & (
                np.abs(np.arange(4, len(window) - 4) - span) > 8
            )
            irregular &= (mid < h) & (window[:-8] < h) & (window[8:] < h)
            if irregular.sum() < max(3, len(heights) // 10):
                continue
            rows = heights[:, None] + np.arange(1, depth + 1)
            cols = np.arange(x - span, x + span + 1)[present, None]
            white = ((lo[rows, cols] > 155) & ((hi - lo)[rows, cols] < 62)).mean()
            if white < 0.2 or (hi[rows, cols] < 150).mean() < 1 / 32:
                continue
            score = min(0.72, 0.46 + 1.3 * (min(left, right) - y) / h + 0.12 * white)
            if not best or score > best["confidence"]:
                best = {
                    "kind": "peak",
                    "confidence": float(score),
                    "x": float((x + 0.5) / w),
                    "y": float((y + 0.5) / h),
                }
    return best


def boxes(raw):
    a = raw[0].T
    a = a[a[:, 4] >= 0.4]
    b = a[:, :4].copy()
    b[:, :2] -= b[:, 2:] / 2
    idx = np.asarray(
        cv2.dnn.NMSBoxes(b.tolist(), a[:, 4].tolist(), 0.4, 0.5), dtype=int
    ).reshape(-1)
    return a[idx]


def overlap(a, b):
    low = np.maximum(a[:2] - a[2:4] / 2, b[:2] - b[2:4] / 2)
    high = np.minimum(a[:2] + a[2:4] / 2, b[:2] + b[2:4] / 2)
    i = np.maximum(high - low, 0).prod()
    return i / (a[2] * a[3] + b[2] * b[3] - i + 1e-8)


def hotspot(m):
    m = cv2.GaussianBlur(m, (0, 0), 2)
    hi = m.max()
    if hi <= 1e-6:
        return None
    m = m / hi
    _, labels = cv2.connectedComponents((m >= 0.35).astype(np.uint8))
    mass = np.bincount(labels.ravel(), weights=(m * m).ravel())
    if len(mass) < 2:
        return None
    key = 1 + mass[1:].argmax()
    y, x = np.nonzero(labels == key)
    weights = m[y, x] ** 2
    return [
        float((np.average(x, weights=weights) + 0.5) / m.shape[1]),
        float((np.average(y, weights=weights) + 0.5) / m.shape[0]),
    ]


def attention(im, s):
    x = np.asarray(im.resize((256, 192), Image.Resampling.LANCZOS), np.float32) / 255.0
    x = (x - [0.485, 0.456, 0.406]) / [0.229, 0.224, 0.225]
    y = s.run(None, {"input": x.transpose(2, 0, 1)[None].astype(np.float32)})[
        0
    ].squeeze()
    m = 1 / (1 + np.exp(-np.clip(y, -50, 50)))

    return cv2.resize(m, (128, 128), interpolation=cv2.INTER_AREA)


def fingerprint(im):
    # 相近时间内比较亮度梯度和分区色彩，避免纯靠连拍时间合并。
    gray = cv2.cvtColor(im, cv2.COLOR_RGB2GRAY)
    small = cv2.resize(gray, (9, 8), interpolation=cv2.INTER_AREA)
    if int(np.ptp(small)) < 20:
        return ""
    bits = np.packbits(small[:, 1:] > small[:, :-1])
    cells = cv2.resize(im, (3, 3), interpolation=cv2.INTER_AREA)
    return (bits.tobytes() + cells.tobytes()).hex()


def letterbox(im):
    h, w = im.shape[:2]
    r = 640 / max(h, w)
    W, H = max(1, round(w * r)), max(1, round(h * r))
    X, Y = (640 - W) // 2, (640 - H) // 2
    pad = np.full((640, 640, 3), 114, np.uint8)
    pad[Y : Y + H, X : X + W] = cv2.resize(im, (W, H))
    return pad, (X, Y, W, H)


def people(layout, pose, det, proto):
    X, Y, W, H = layout
    p = boxes(pose)
    a = boxes(det)
    pts = []
    if (
        len(a) <= 1
        and len(p) <= 1
        and (len(a) * len(p) == 0 or overlap(a[0], p[0]) >= 0.5)
    ):
        if len(a):
            z = a[0]
            mask = (z[-32:] @ proto[0].reshape(32, -1)).reshape(160, 160)
            yy, xx = np.nonzero(mask > 0)
            x, y = xx * 4 + 2, yy * 4 + 2
            ok = (
                (abs(x - z[0]) < z[2] / 2)
                & (abs(y - z[1]) < z[3] / 2)
                & (x >= X)
                & (x < X + W)
                & (y >= Y)
                & (y < Y + H)
            )
            x, y = (x[ok] - X) / W, (y[ok] - Y) / H
            if (
                z[4] >= 0.6
                and 0.007 <= len(x) * 16 / (W * H) <= 0.82
                and np.ptp(y) >= 1 / 12
                and np.ptp(x) >= 1 / 30
            ):
                wt = 1 / (1 + np.exp(-np.clip(mask[yy[ok], xx[ok]], -30, 30)))
                pts.append(
                    {
                        "kind": "silhouette",
                        "confidence": float(z[4]),
                        "x": np.average(x, weights=wt),
                        "y": np.average(y, weights=wt),
                        "box": {
                            "x": x.min(),
                            "y": y.min(),
                            "width": np.ptp(x),
                            "height": np.ptp(y),
                        },
                    }
                )
        if len(p):
            k = p[0, 5:].reshape(17, 3)
            for i, name in zip(
                [5, 11, 13, 15], ["shoulders", "hips", "knees", "ankles"]
            ):
                pair = k[i : i + 2]
                xy = (pair[:, :2] - [X, Y]) / [W, H]
                if pair[:, 2].min() >= 0.5 and xy.min() >= 0 and xy.max() <= 1:
                    x, y = xy.mean(axis=0)
                    pts.append(
                        {
                            "kind": name,
                            "confidence": float(pair[:, 2].min()),
                            "x": x,
                            "y": y,
                        }
                    )
    # 每个姿态的两只眼睛成对传输，调度端只接受唯一落在同一张可见脸内的眼对。
    subjects = p if len(p) else a
    for person in subjects[:5]:
        x, y, bw, bh, confidence = person[:5]
        l, t = np.maximum(0, [(x - bw / 2 - X) / W, (y - bh / 2 - Y) / H])
        right, bottom = np.minimum(1, [(x + bw / 2 - X) / W, (y + bh / 2 - Y) / H])
        if l >= right or t >= bottom or confidence < 0.6:
            continue
        pts.append(
            {
                "kind": "person",
                "x": (l + right) / 2,
                "y": (t + bottom) / 2,
                "confidence": confidence,
                "box": {"x": l, "y": t, "width": right - l, "height": bottom - t},
            }
        )
        if len(p):
            pair = person[5:].reshape(17, 3)[1:3]
            xy = (pair[:, :2] - [X, Y]) / [W, H]
            if pair[:, 2].min() >= 0.5 and xy.min() >= 0 and xy.max() <= 1:
                pts.extend(
                    {"kind": "eye", "x": u, "y": v, "confidence": pair[i, 2]}
                    for i, (u, v) in enumerate(xy)
                )
    return pts


def decode(j):
    # 长条预览在 JPEG 解码器内降采样。坐标仍归一化到原展示版尺寸。
    with Image.open(io.BytesIO(j)) as info:
        w, h = info.size
        if info.format != "JPEG" or w * h > 80000000 or max(w, h) > 65500:
            raise ValueError("invalid preview")
        if w * h > 6000000 or max(w, h) > 4096:
            for divisor in (2, 4, 8):
                sw, sh = (w + divisor - 1) // divisor, (h + divisor - 1) // divisor
                if sw * sh <= 3000000 and max(sw, sh) <= 4096:
                    break
            info.draft("RGB", (max(1, w // divisor), max(1, h // divisor)))
            # 超长图经过 1/8 JPEG 降采样后，长边仍可能超过 4096。
            # 先确认实际解码像素预算，再等比缩小，不拉伸或裁掉两端。
            if info.width * info.height > 3000000 or max(info.size) > 8192:
                raise ValueError("unsupported JPEG reduction")
            if max(info.size) > 4096:
                info.thumbnail((4096, 4096), Image.Resampling.LANCZOS)
            return np.asarray(info.convert("RGB")), w, h
    im = cv2.imdecode(
        np.frombuffer(j, np.uint8), cv2.IMREAD_COLOR_RGB | cv2.IMREAD_IGNORE_ORIENTATION
    )
    if im is None or im.shape[:2] != (h, w):
        raise ValueError("bad JPEG")
    return im, w, h


def analyze(j, flags, models):
    im, w, h = decode(j)
    pts = []
    with Image.fromarray(im) as rgb:
        heat = attention(rgb, models["cocoA"])
    point = hotspot(heat)
    if (
        point
        and np.ptp(
            cv2.resize(im, (32, 32), interpolation=cv2.INTER_AREA).astype(np.int16),
            axis=(0, 1),
        ).max()
        > 28
    ):
        pts.append(
            {"kind": "saliency", "x": point[0], "y": point[1], "confidence": 0.7}
        )
    if flags & 1 and (mountain := peak(im)):
        pts.append(mountain)
    pad, layout = letterbox(im)
    del im
    x, y, width, height = layout
    signature = fingerprint(pad[y : y + height, x : x + width])
    blob = cv2.dnn.blobFromImage(pad, 1 / 255, swapRB=False)

    def infer(session):
        return session.run(None, {session.get_inputs()[0].name: blob})

    det, proto = infer(models["seg"])
    result = review.analyze(pad, layout, heat, det, proto)
    if flags & 2:
        pts.extend(people(layout, infer(models["pose"])[0], det, proto))
    return {
        "width": w,
        "height": h,
        "points": pts,
        "review": result,
        "signature": signature,
    }


def read_exact(src, n):
    parts = bytearray()
    while len(parts) < n:
        data = src.read(n - len(parts))
        if not data:
            raise EOFError("short frame")
        parts.extend(data)
    return bytes(parts)


def serve(src, dst, models):
    if read_exact(src, 32) != RECIPE:
        raise ValueError("recipe mismatch")
    dst.write(RECIPE.hex().encode() + b"\n")
    dst.flush()
    while first := src.read(1):
        flags = first[0]
        n = struct.unpack(">I", read_exact(src, 4))[0]
        if flags > 3 or not 0 < n <= 32 * 1024 * 1024:
            raise ValueError("invalid frame")
        jpeg = read_exact(src, n)
        try:
            result = analyze(jpeg, flags, models)
        except (ValueError, cv2.error, OSError, Image.DecompressionBombError):
            result = {"error": "invalid preview"}
        dst.write(
            json.dumps(
                result, allow_nan=False, default=float, separators=(",", ":")
            ).encode()
            + b"\n"
        )
        dst.flush()


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--models", type=Path, default=Path("/models"))
    parser.add_argument("--helper", action="store_true")
    parser.add_argument("--cuda", action="store_true")
    args = parser.parse_args()
    models = sessions(args.models, args.cuda)
    if not args.helper:
        serve(sys.stdin.buffer, sys.stdout.buffer, models)
        return
    # 不在辅助机持有账号目录、预览路径、索引或发布权限。
    with subprocess.Popen(
        [
            "ssh",
            "-T",
            "-oBatchMode=yes",
            "-oServerAliveInterval=20",
            "nas",
            "cd ~/.unimich-photography && ./run.sh helper "
            + ("cuda" if args.cuda else "mac" if sys.platform == "darwin" else "cpu"),
        ],
        stdin=subprocess.PIPE,
        stdout=subprocess.PIPE,
    ) as bridge:
        try:
            serve(bridge.stdout, bridge.stdin, models)
        finally:
            bridge.stdin.close()
        if bridge.wait():
            raise RuntimeError("coordinator failed")


if __name__ == "__main__":
    main()
