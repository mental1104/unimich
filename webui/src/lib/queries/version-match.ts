import { getAssetMediaUrl } from '#lib/utils.ts';
import type { Size } from '#lib/utils/container-utils.ts';
import { matchesAspect } from '#lib/utils/photo-review.ts';
import type { Geometry } from '#lib/utils/version-geometry.ts';
import { AssetMediaSize, type AssetResponseDto } from '@immich/sdk';

const side = 96;
async function read(asset: AssetResponseDto, size: Size, signal: AbortSignal) {
  const url = getAssetMediaUrl({ id: asset.id, size: AssetMediaSize.Preview, cacheKey: asset.thumbhash });
  const response = await fetch(url, { signal });
  if (!response.ok) return;
  const image = await createImageBitmap(await response.blob());
  try {
    if (!matchesAspect(image, size)) return;
    const canvas = document.createElement('canvas');
    canvas.width = canvas.height = side;
    const context = canvas.getContext('2d');
    if (!context) return;
    context.drawImage(image, 0, 0, side, side);
    const { data } = context.getImageData(0, 0, side, side);
    return Float32Array.from(
      { length: side * side },
      (_, i) => data[i * 4] * 0.3 + data[i * 4 + 1] * 0.59 + data[i * 4 + 2] * 0.11,
    );
  } finally {
    image.close();
  }
}

// 只对已有来源的外部成片尝试同方向等比裁剪。分开采样搜索和复核，低纹理、重复图案或局部不一致均放弃。
export function estimateCrop(a: Float32Array, b: Float32Array, source: Size, target: Size): Geometry | undefined {
  const ratio = (target.height * source.width) / (target.width * source.height);
  const limit = side / Math.max(1, ratio);
  if (limit < side / 2 || ratio < 0.5) return;
  function score(x: number, y: number, w: number, n: number, ox = 0, oy = 0, span = 1) {
    let s = 0,
      t = 0,
      u = 0,
      v = 0,
      c = 0;
    for (let j = 0; j < n; j++) {
      const yy = oy + (span * (j + 0.5)) / n;
      for (let i = 0; i < n; i++) {
        const xx = ox + (span * (i + 0.5)) / n;
        const l = a[Math.floor(y + yy * w * ratio) * side + Math.floor(x + xx * w)];
        const r = b[Math.floor(yy * side) * side + Math.floor(xx * side)];
        s += l;
        t += r;
        u += l * l;
        v += r * r;
        c += l * r;
      }
    }
    const count = n * n;
    const p = u - (s * s) / count,
      q = v - (t * t) / count;
    return Math.min(p, q) > count * 64 ? (c - (s * t) / count) / Math.sqrt(p * q) : -1;
  }
  const candidates = [];
  for (let w = limit; w >= limit * 0.55; w -= 3) {
    for (let y = 0; y <= side - w * ratio + 0.001; y += 3) {
      for (let x = 0; x <= side - w + 0.001; x += 3) {
        const value = score(x, y, w, 8);
        if (value > 0.72) candidates.push({ x, y, w, value });
      }
    }
  }
  candidates.sort((a, b) => b.value - a.value);
  let best = candidates[0];
  if (!best) return;
  const first = best;
  for (let w = first.w - 2; w <= first.w + 2 && w <= limit; w++) {
    for (let y = Math.max(0, first.y - 2); y <= Math.min(first.y + 2, side - w * ratio); y++) {
      for (let x = Math.max(0, first.x - 2); x <= Math.min(first.x + 2, side - w); x++) {
        const value = score(x, y, w, 8);
        if (value > best.value) best = { x, y, w, value };
      }
    }
  }
  const { x, y, w } = best;
  if (
    score(x, y, w, 19) < 0.94 ||
    candidates.some(
      (p) => p.value > best.value - 0.05 && Math.max(Math.abs(p.x - x), Math.abs(p.y - y), Math.abs(p.w - w)) > 6,
    )
  )
    return;
  for (const ox of [0, 0.5]) for (const oy of [0, 0.5]) if (score(x, y, w, 9, ox, oy, 0.5) < 0.84) return;
  const scale = (target.width * side) / (source.width * w);
  return {
    ...target,
    matrix: [scale, 0, 0, scale, (-x * source.width * scale) / side, (-y * source.height * scale) / side],
  };
}
export async function matchPreviews(
  parent: AssetResponseDto,
  asset: AssetResponseDto,
  source: Size,
  target: Size,
  signal: AbortSignal,
) {
  const [a, b] = await Promise.all([read(parent, source, signal), read(asset, target, signal)]);
  if (a && b && !signal.aborted) return estimateCrop(a, b, source, target);
}
