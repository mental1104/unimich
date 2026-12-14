import type { Point, Size } from '#lib/utils/container-utils.ts';
import {
  estimateFocusPoints,
  matchesAspect,
  photoSettings,
  projectRegion,
  type PhotoExif,
} from '#lib/utils/photo-review.ts';
import type { AssetFaceResponseDto } from '@immich/sdk';
import type { MessageFormatter } from 'svelte-i18n';

export type Rule = 'thirds' | 'center' | 'golden';
export type Box = Point & Size;
export const joints = ['shoulders', 'hips', 'knees', 'ankles'] as const;
type Detection = Point & {
  kind: 'eye' | 'face' | 'person' | 'peak' | 'saliency' | 'silhouette' | (typeof joints)[number];
  confidence: number;
  box?: Box;
};
export type CompositionAnalysis = Size & { points: Detection[]; topic?: string };
export type Marker = Point & {
  kind: Detection['kind'] | 'eyes' | 'group' | 'focus' | 'estimated' | 'subject' | 'manual' | 'contrast';
  confidence?: number;
  box?: Box;
};
export type Crop = Point & { scale: number };
export const fullFrame: Crop = { x: 0, y: 0, scale: 1 };
export const minScale = 0.65;

export function inFrame(p?: Point): p is Point {
  return !!p && Number.isFinite(p.x) && Number.isFinite(p.y) && p.x >= 0 && p.x <= 1 && p.y >= 0 && p.y <= 1;
}

function validBox(box: Box) {
  return inFrame(box) && box.width > 0 && box.height > 0 && box.x + box.width <= 1 && box.y + box.height <= 1;
}

// 推理坐标由单精度浮点数导出。贴边框的起点与宽高相加可能略大于 1。
function analysisBox(box?: Box) {
  if (!box || validBox(box)) return box;
  if (box.x + box.width > 1 + 1e-7 || box.y + box.height > 1 + 1e-7) return;
  const clipped = { ...box, width: Math.min(box.width, 1 - box.x), height: Math.min(box.height, 1 - box.y) };
  return validBox(clipped) ? clipped : undefined;
}

const kinds = new Set(['eye', 'face', 'person', 'peak', 'saliency', 'silhouette', ...joints]);

// 分析和人脸坐标都基于已经转正的预览。不能再应用一次原片方向。
export function analysisMarkers(analysis: CompositionAnalysis | undefined, frame: Size): Marker[] {
  if (!analysis || !matchesAspect(analysis, frame) || !Array.isArray(analysis.points)) return [];
  return analysis.points
    .filter(
      (p) => inFrame(p) && kinds.has(p.kind) && Number.isFinite(p.confidence) && p.confidence >= 0 && p.confidence <= 1,
    )
    .map((p) => ({ ...p, box: analysisBox(p.box) }));
}

export function faceMarkers(faces: AssetFaceResponseDto[], frame: Size): Marker[] {
  const result: Marker[] = [];
  for (const face of faces) {
    const { imageWidth: width, imageHeight: height, boundingBoxX1: x, boundingBoxY1: y } = face;
    if (face.person?.isHidden || !matchesAspect({ width, height }, frame)) continue;
    const box = {
      x: x / width,
      y: y / height,
      width: (face.boundingBoxX2 - x) / width,
      height: (face.boundingBoxY2 - y) / height,
    };
    if (validBox(box)) result.push({ kind: 'face', x: box.x + box.width / 2, y: box.y + box.height / 2, box });
  }
  return result;
}

// 复用看图页的机型、画幅与 EXIF 方向校验。普通主体区域不参与对焦距离比较。
export function cameraMarkers(exif: PhotoExif | undefined, frame: Size, edited: boolean): Marker[] {
  if (edited || !Array.isArray(exif?.capture?.regions)) return [];
  const result: Marker[] = [];
  for (const region of exif.capture.regions) {
    const r = projectRegion(region, exif.orientation, frame);
    if (!r) continue;
    const { x, y, width, height } = r;
    result.push({
      x,
      y,
      kind: r.subject ? 'subject' : 'focus',
      box: width ? { x: x - width / 2, y: y - height / 2, width, height } : undefined,
    });
  }
  if (result.length > 0) return result;
  return estimateFocusPoints(exif, frame).map(({ x, y }) => ({ kind: 'estimated', x, y }));
}

// 缺少显著性数据时只估算亮度边缘的重心。平坦区域、透明边缘不产生伪主体。
export function contrastCenter({ width, height, luma }: Size & { luma: Int16Array }): Marker | undefined {
  let sum = 0;
  let sx = 0;
  let sy = 0;
  for (let y = 1; y < height - 1; y++) {
    for (let x = 1; x < width - 1; x++) {
      const i = y * width + x;
      if (luma[i] < 0 || luma[i - 1] < 0 || luma[i + 1] < 0 || luma[i - width] < 0 || luma[i + width] < 0) continue;
      const weight = Math.abs(luma[i + 1] - luma[i - 1]) + Math.abs(luma[i + width] - luma[i - width]);
      sum += weight;
      sx += (x + 0.5) * weight;
      sy += (y + 0.5) * weight;
    }
  }
  if (sum > 0) return { kind: 'contrast', x: sx / sum / width, y: sy / sum / height };
}

export function guides(rule: Rule) {
  const near = rule === 'thirds' ? 1 / 3 : (3 - Math.sqrt(5)) / 2;
  return rule === 'center' ? [0.5] : [near, 1 - near];
}

export function diagonal(a: Point, b: Point, frame: Size) {
  return Math.hypot((a.x - b.x) * frame.width, (a.y - b.y) * frame.height) / Math.hypot(frame.width, frame.height);
}

export function nearestGuide(p: Point, rule: Rule) {
  const lines = guides(rule);
  const nearest = (v: number) => (v > 0.5 ? lines.at(-1)! : lines[0]);
  return { x: nearest(p.x), y: nearest(p.y) };
}

export function projectPoint(p: Point, crop: Crop): Point {
  return { x: (p.x - crop.x) / crop.scale, y: (p.y - crop.y) / crop.scale };
}

export function sourcePoint(p: Point, crop: Crop): Point {
  return { x: crop.x + p.x * crop.scale, y: crop.y + p.y * crop.scale };
}

// 保持画幅且不补边。缩到允许的最小范围仍不能对齐时，保留实际偏差。
export function alignCrop(p: Point, target: Point, axes: 'x' | 'y' | 'xy' = 'xy'): Crop {
  const limit = (v: number, t: number) => Math.min(v / t, (1 - v) / (1 - t));
  // 单轴对齐时，另一方向保留原位置，避免画面边沿的 0/0 或不必要的放大。
  const scale = Math.max(
    minScale,
    Math.min(1, axes === 'y' ? 1 : limit(p.x, target.x), axes === 'x' ? 1 : limit(p.y, target.y)),
  );
  return panCrop(
    { scale, x: p.x - (axes === 'y' ? p.x : target.x) * scale, y: p.y - (axes === 'x' ? p.y : target.y) * scale },
    p,
  );
}

// 允许拖动预览，但不把当前分析点拖出画面。
export function panCrop(crop: Crop, p: Point): Crop {
  const { scale } = crop;
  const clamp = (v: number, anchor: number) => Math.min(1 - scale, anchor, Math.max(0, anchor - scale, v));
  return { x: clamp(crop.x, p.x), y: clamp(crop.y, p.y), scale };
}

export function cutsSubject(crop: Crop, points: Marker[]) {
  return points.some((p) => {
    if (!['eye', 'face', 'person', 'silhouette', 'peak'].includes(p.kind)) return false;
    const { x, y, width, height } = p.box ?? { ...p, width: 0, height: 0 };
    return x < crop.x || y < crop.y || x + width > crop.x + crop.scale || y + height > crop.y + crop.scale;
  });
}

// 相机可能保存分数或十进制秒数，不按拍摄参数臆测运动或弃片。
export function exposureSeconds(value?: string | null) {
  const match = /^(\d+(?:\.\d+)?|\.\d+)(?:\/(\d+(?:\.\d+)?|\.\d+))?$/.exec(value?.trim() ?? '');
  if (!match) return;
  const seconds = Number(match[1]) / Number(match[2] ?? 1);
  return seconds > 0 && Number.isFinite(seconds) ? seconds : undefined;
}

// 单片和对照页采用相同的有效值过滤，保留合法的零补偿。
export function compositionFields(exif: PhotoExif, t: MessageFormatter, locale: string) {
  const positive = (n?: number | null) => (n && n > 0 && Number.isFinite(n) ? n : undefined);
  const values = photoSettings(
    {
      ...exif,
      iso: positive(exif.iso),
      focalLength: positive(exif.focalLength),
      fNumber: positive(exif.fNumber),
      exposureTime: exposureSeconds(exif.exposureTime) ? exif.exposureTime?.trim() : undefined,
    },
    t,
    locale,
  );
  return [...values.exposure, ...values.whiteBalance];
}
