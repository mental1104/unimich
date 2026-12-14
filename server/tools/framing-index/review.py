"""Derive a photo review from the worker's RGB preview, FastSal and YOLO Seg outputs."""

import base64

import cv2
import numpy as np

# 首轮小样的候选试验线。类别分只用于去重与筛出候选，不是主体得分。
MIN_SCORE = 0.30
MAX_OBJECTS = 8
MAX_SPOTS = 5
MAX_OUTLINE = 32
_SRGB = np.arange(256, dtype=np.float32) / 255
_LINEAR = np.where(_SRGB > 0.04045, ((_SRGB + 0.055) / 1.055) ** 2.4, _SRGB / 12.92)


def _lightness(rgb):
    r, g, b = rgb.transpose(2, 0, 1)
    y = 0.2126 * _LINEAR[r] + 0.7152 * _LINEAR[g] + 0.0722 * _LINEAR[b]
    return np.where(y > 0.008856, 116 * np.cbrt(y) - 16, 903.3 * y)


def _context(photo):
    light = _lightness(cv2.resize(photo, (256, 256), interpolation=cv2.INTER_AREA))
    bands = [round(float(np.median(b)), 1) for b in np.array_split(light, 3)]

    # 竖向边缘的梯度近水平，统计方向在 20° 内、且占该格过半能量的网格。
    def cells(a):
        return a.reshape(8, 32, 8, 32).mean(axis=(1, 3))

    dy, dx = np.gradient(light)
    mag = np.hypot(dx, dy)
    vertical = cells(mag * (np.abs(dy) < np.abs(dx) * np.tan(np.pi / 9)))
    edges = cells(mag)
    return bands, int(np.count_nonzero((edges > 2) & (vertical > 0.5 * edges)))


def _attention(heat):
    response = cv2.GaussianBlur(heat, (0, 0), 2)
    high = float(response.max())
    if high <= 1e-6:
        response.fill(0)
    else:
        response /= high
    small = cv2.resize(response, (64, 64), interpolation=cv2.INTER_AREA)
    ok, png = cv2.imencode(".png", np.uint8(small * 255 + 0.5))
    if not ok:
        raise ValueError("cannot encode attention map")
    encoded = base64.b64encode(png).decode("ascii")

    # 平方响应按总量归一化。A50 使用全图，热点只显示较强的连通区域。
    energy = response**2
    total = float(energy.sum(dtype=np.float64))
    if total == 0:
        return energy, np.zeros_like(energy, dtype=bool), 100.0, [], encoded
    cumulative = np.cumsum(np.sort(energy.ravel())[::-1], dtype=np.float64)
    a50 = round(
        100 * (int(np.searchsorted(cumulative, total / 2)) + 1) / energy.size, 2
    )
    _, labels = cv2.connectedComponents((response >= 0.35).astype(np.uint8))
    mass = np.bincount(labels.ravel(), weights=energy.ravel())
    spots = []
    order = np.argsort(-mass[1:], kind="stable")[:MAX_SPOTS] + 1
    for label in order:
        y, x = np.nonzero(labels == label)
        weight = energy[y, x]
        spots.append(
            {
                "x": round(float(np.average(x + 0.5, weights=weight)) / 128, 4),
                "y": round(float(np.average(y + 0.5, weights=weight)) / 128, 4),
                "mass": round(float(mass[label]) * 100 / total, 2),
            }
        )
    return energy, labels == order[0], a50, spots, encoded


def _outline(mask, xs, ys):
    contours, _ = cv2.findContours(mask, cv2.RETR_EXTERNAL, cv2.CHAIN_APPROX_SIMPLE)
    path = max(contours, key=cv2.contourArea)
    # 面积和重心用全部掩码像素，近似外轮廓仅供查看。
    if cv2.contourArea(path) == 0:
        return None
    epsilon = 0.5
    while len(path) > MAX_OUTLINE:
        path = cv2.approxPolyDP(path, epsilon, True)
        epsilon *= 1.5
    if len(path) < 3:
        return None
    return [
        {"x": round(float(xs[x]), 4), "y": round(float(ys[y]), 4)}
        for x, y in path[:, 0]
    ]


def _proposals(det, layout):
    x, y, w, h = layout
    rows = det[0].T
    scores = rows[:, 4:84].max(axis=1)
    if scores.max() > 1:
        raise ValueError("invalid detection score")
    keep = np.flatnonzero(scores >= MIN_SCORE)
    rows, scores = rows[keep], scores[keep]
    classes = rows[:, 4:84].argmax(axis=1)
    low = np.maximum(rows[:, :2] - rows[:, 2:4] / 2, [x, y])
    high = np.minimum(rows[:, :2] + rows[:, 2:4] / 2, [x + w, y + h])
    valid = (high > low).all(axis=1)
    boxes = np.column_stack((low, high - low))
    indices = []
    truncated = False
    for category in np.unique(classes):
        group = np.flatnonzero(valid & (classes == category))
        if not len(group):
            continue
        truncated |= len(group) > 128
        chosen = cv2.dnn.NMSBoxes(
            boxes[group].tolist(), scores[group].tolist(), 0.0, 0.5, top_k=128
        )
        indices.extend(group[np.asarray(chosen, dtype=int).reshape(-1)])
    indices.sort(key=lambda i: -scores[i])
    # 不让密集场景或损坏的掩码造成无界的逐框解码。
    return [
        (rows[i, 84:], int(classes[i]), float(scores[i]), low[i], high[i])
        for i in indices[:64]
    ], truncated or len(indices) > 64


def _objects(pad, layout, det, proto, energy, principal):
    x, y, w, h = layout
    centers = np.arange(160) * 4 + 2
    xs, ys = (centers - x) / w, (centers - y) / h
    valid = ((ys >= 0) & (ys < 1))[:, None] & ((xs >= 0) & (xs < 1))
    average = float(energy.mean())
    masks = []
    objects = []
    supported = set()
    proposals, truncated = _proposals(det, layout)
    for coeff, category, score, low, high in proposals:
        x0, y0 = np.searchsorted(centers, low)
        x1, y1 = np.searchsorted(centers, high)
        if x0 >= x1 or y0 >= y1:
            continue
        # 只在候选框内解码 32 通道原型。掩码保留在 160 格，避免逐个上采样到原图。
        logits = np.einsum("k,kij->ij", coeff, proto[0, :, y0:y1, x0:x1])
        mask = np.zeros((160, 160), np.uint8)
        mask[y0:y1, x0:x1] = logits > 0
        count = cv2.countNonZero(mask)
        if not count:
            continue
        if any(
            cv2.countNonZero(mask & prev) > 0.8 * cv2.countNonZero(mask | prev)
            for prev in masks
        ):
            continue
        if len(objects) == MAX_OBJECTS:
            truncated = True
            break
        r, c = np.nonzero(mask)
        samples = (ys[r] * 128).astype(int), (xs[c] * 128).astype(int)
        hot = energy[samples]
        # 物体可以跨多个热区，但不能仅靠次要热区的响应被指定为主角。
        if hot[principal[samples]].sum() > 0.2 * hot.sum():
            supported.add(len(objects))
        density = float(hot.mean()) / average if average else 0
        item = {
            "classId": category,
            "score": round(score, 4),
            "x": round(float(xs[c].mean()), 4),
            "y": round(float(ys[r].mean()), 4),
            "area": round(min(100.0, count * 1600 / (w * h)), 3),
            "density": round(min(10000.0, density), 2),
            "delta": None,
        }
        outline = _outline(mask, xs, ys)
        if outline:
            item["outline"] = outline
        objects.append(item)
        masks.append(mask)
    if masks:
        light = _lightness(cv2.resize(pad, (160, 160), interpolation=cv2.INTER_AREA))
        background = valid & ~np.logical_or.reduce(masks)
        for item, mask in zip(objects, masks):
            near = cv2.dilate(mask, np.ones((5, 5), np.uint8))
            far = cv2.dilate(mask, np.ones((17, 17), np.uint8))
            ring = background & (far > near)
            if ring.any():
                diff = np.median(light[mask > 0]) - np.median(light[ring])
                item["delta"] = round(float(diff), 1)
    return objects, supported, truncated


def _role(objects, supported, spots, a50, vertical, truncated):
    if not spots:
        return "uncertain", []
    # 以占幅 × 相对热度估计响应份额。保留足够突出的小物体，排除仅因占幅大而入选的背景。
    share = [o["area"] * o["density"] for o in objects]
    active = sorted(
        (i for i, o in enumerate(objects) if o["density"] >= 1.5 and share[i] >= 5),
        key=share.__getitem__,
        reverse=True,
    )
    dispersed = a50 >= 10 or (a50 >= 6 and vertical >= 16)
    if dispersed and (not active or (len(active) >= 4 and share[active[0]] < 25)):
        return "overall", []
    if truncated:
        return "uncertain", []
    if active:
        first = active[0]
        peers = [i for i in active if share[i] >= 0.30 * share[first]]
        if supported.isdisjoint(peers):
            return "uncertain", []
        if len(peers) > 1:
            # 一个热点可覆盖多个物体。若个体单位热度相差悬殊，先保留冲突。
            density = [objects[i]["density"] for i in peers]
            if max(density) <= 4 * min(density) and sum(share[i] for i in peers) >= 16:
                return "group", peers
        elif share[first] >= 15:
            return "single", [first]
    if not objects and a50 <= 5 and vertical < 16:
        # 无类别的集中热点也可给出单个落点。紧贴边缘时保留待确认。
        lead = spots[0]
        dominant = len(spots) == 1 or lead["mass"] >= 2 * spots[1]["mass"]
        if (
            dominant
            and lead["mass"] >= 45
            and all(0.08 <= lead[k] <= 0.92 for k in ("x", "y"))
        ):
            return "single", []
    return "uncertain", []


def _lighting(objects, picks, bands):
    deltas = [objects[i]["delta"] for i in picks if objects[i]["delta"] is not None]
    if deltas:
        delta = np.median(deltas)
        if abs(delta) >= 10:
            return "bright" if delta > 0 else "dark"
    top, middle, bottom = bands
    if abs(top - bottom) >= 20 and min(top, bottom) <= middle <= max(top, bottom):
        return "layered"
    return "balanced"


def analyze(pad, layout, heat, det, proto):
    """Analyze one letterboxed RGB image, using normalized, unpadded output coordinates."""
    x, y, w, h = layout
    if (
        pad.shape != (640, 640, 3)
        or pad.dtype != np.uint8
        or not (0 <= x < x + w <= 640 and 0 <= y < y + h <= 640)
        or heat.shape != (128, 128)
        or det.shape != (1, 116, 8400)
        or proto.shape != (1, 32, 160, 160)
        or not all(np.isfinite(a).all() for a in (heat, det, proto))
        or heat.min() < 0
        or heat.max() > 1
    ):
        raise ValueError("invalid review inputs")
    bands, vertical = _context(pad[y : y + h, x : x + w])
    energy, principal, a50, spots, encoded = _attention(heat)
    objects, supported, truncated = _objects(pad, layout, det, proto, energy, principal)
    role, picks = _role(objects, supported, spots, a50, vertical, truncated)
    return {
        "role": role,
        "light": _lighting(objects, picks, bands),
        "a50": a50,
        "vertical": vertical,
        "bands": bands,
        "spots": spots,
        "objects": objects,
        "picks": picks,
        "heat": encoded,
        "truncated": truncated,
    }
