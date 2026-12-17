import type { Point, Size } from './container-utils.ts';
import {
  estimateFocusPoints,
  matchesAspect,
  projectRegion,
  type FocusPoint,
  type FocusRegion,
  type PhotoExif,
} from './photo-review.ts';

// 像素边界坐标。原片已按 EXIF 摆正，矩阵仅包含后续编辑，保留亚像素精度。
export type Matrix = [number, number, number, number, number, number];
export type Geometry = Size & { matrix: Matrix };
export type Operation = { action: string; parameters: unknown };
export const identity: Matrix = [1, 0, 0, 1, 0, 0];
export function compose([a, b, c, d, e, f]: Matrix, [u, v, w, z, x, y]: Matrix): Matrix {
  return [a * u + c * v, b * u + d * v, a * w + c * z, b * w + d * z, a * x + c * y + e, b * x + d * y + f];
}
export function geometry(input: Geometry, edits: Operation[]): Geometry | undefined {
  let { width, height, matrix } = input;
  if (
    [width, height].some((n) => !(Number.isSafeInteger(n) && n > 0 && n <= 200_000)) ||
    !Array.isArray(edits) ||
    edits.length > 4
  )
    return;
  for (const [index, edit] of edits.entries()) {
    const p = edit?.parameters as Point & Size & { angle: number; axis: string };
    if (!p) return;
    switch (edit.action) {
      case 'crop': {
        const { x, y, width: w, height: h } = p;
        if (
          index !== 0 ||
          [x, y, w, h].some((v) => !Number.isSafeInteger(v)) ||
          x < 0 ||
          y < 0 ||
          w < 1 ||
          h < 1 ||
          x + w > width ||
          y + h > height
        )
          return;
        matrix = compose([1, 0, 0, 1, -x, -y], matrix);
        width = w;
        height = h;
        break;
      }
      case 'rotate': {
        const rotations: Matrix[] = [
          identity,
          [0, 1, -1, 0, height, 0],
          [-1, 0, 0, -1, width, height],
          [0, -1, 1, 0, 0, width],
        ];
        if (![0, 90, 180, 270].includes(p.angle)) return;
        matrix = compose(rotations[p.angle / 90], matrix);
        if (p.angle % 180) [width, height] = [height, width];
        break;
      }
      case 'mirror': {
        if (p.axis !== 'horizontal' && p.axis !== 'vertical') return;
        matrix = compose(p.axis === 'horizontal' ? [-1, 0, 0, 1, width, 0] : [1, 0, 0, -1, 0, height], matrix);
        break;
      }
      default: {
        return;
      }
    }
  }
  return { width, height, matrix };
}

export type Projection = { source: Size; output: Geometry; exif: PhotoExif; estimated?: boolean; manual?: Point };
export function mapPoint({ source, output }: Projection, p: Point) {
  const [a, b, c, d, e, f] = output.matrix;
  const x = (a * p.x * source.width + c * p.y * source.height + e) / output.width;
  const y = (b * p.x * source.width + d * p.y * source.height + f) / output.height;
  if (x >= 0 && x <= 1 && y >= 0 && y <= 1) return { x, y };
}
export function projectFocus(map: Projection, frame: Size) {
  if (!matchesAspect(map.output, frame)) return;
  const { exif, source, output } = map;
  const [a, b, c, d] = output.matrix;
  const boxes: FocusRegion[] = [],
    points: FocusPoint[] = [];
  let outside = 0;
  for (const r of exif.capture?.regions ?? []) {
    const box = projectRegion(r, exif.orientation, source);
    if (!box) continue;
    const center = mapPoint(map, box);
    if (!center) {
      outside++;
      continue;
    }
    const w = box.width * source.width,
      h = box.height * source.height;
    boxes.push({
      ...box,
      ...center,
      width: (Math.abs(a * w) + Math.abs(c * h)) / output.width,
      height: (Math.abs(b * w) + Math.abs(d * h)) / output.height,
    });
  }
  for (const point of estimateFocusPoints(exif, source)) {
    const center = mapPoint(map, point);
    if (center) points.push({ ...point, ...center });
    else outside++;
  }
  return { boxes, points, outside, manual: map.manual && mapPoint(map, map.manual), estimated: map.estimated };
}
