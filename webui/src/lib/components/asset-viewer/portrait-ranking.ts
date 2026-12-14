import type { FramingEntry } from '#lib/queries/framing.query.ts';
import type { Point, Size } from '#lib/utils/container-utils.ts';
import {
  analysisMarkers,
  diagonal,
  guides,
  inFrame,
  nearestGuide,
  type Marker,
  type Rule,
} from './composition-geometry.ts';
import { portraitPoints } from './portrait-geometry.ts';

export const portraitRules = ['thirdsLine', 'thirds', 'center', 'golden', 'goldenLine', 'eyeLine', 'axis'] as const;
export const portraitAnchors = ['auto', 'body', 'eyes', 'face', 'group', 'manual'] as const;
export type PortraitRule = (typeof portraitRules)[number];
export type PortraitAnchor = (typeof portraitAnchors)[number];
export type PortraitMeasure = {
  point: Marker;
  target: Point;
  grid: Rule;
  axes: 'x' | 'y' | 'xy';
  distance: number;
};

function portraitAnchor({ manual, analysis }: FramingEntry, anchor: PortraitAnchor): Marker | undefined {
  if ((anchor === 'manual' || anchor === 'auto') && inFrame(manual)) {
    return { kind: 'manual', x: manual.x, y: manual.y };
  }
  if (!analysis || anchor === 'manual') return;
  const points = portraitPoints(analysisMarkers(analysis, analysis), false);
  const group = points.find((p) => p.kind === 'group');
  if (anchor === 'group') return group;
  // 合照只按整体范围测量。缺框时也不能随意挑选一人或跨脸组合双眼。
  if (points.filter((p) => p.kind === 'person').length > 1 || points.filter((p) => p.kind === 'face').length > 1) {
    return anchor === 'auto' ? group : undefined;
  }
  // 沿用单张复盘的人物优先级。单眼、峰顶、视觉重心不作为人物参考点。
  return points.find(({ kind }) => {
    if (kind === 'silhouette' || kind === 'person') return anchor === 'auto' || anchor === 'body';
    return (kind === 'eyes' || kind === 'face') && (anchor === 'auto' || anchor === kind);
  });
}

export function portraitMeasure(
  entry: FramingEntry,
  rule: PortraitRule,
  anchor: PortraitAnchor,
): PortraitMeasure | undefined {
  const frame = entry.analysis;
  if (!frame || !(frame.width > 0 && frame.height > 0) || !Number.isFinite(frame.width + frame.height)) return;
  const point = portraitAnchor(entry, rule === 'eyeLine' ? 'eyes' : anchor);
  if (point) return measurePortraitPoint(point, rule, frame);
}

export function measurePortraitPoint(point: Marker, rule: PortraitRule, frame: Size): PortraitMeasure {
  switch (rule) {
    case 'eyeLine': {
      const target = { x: point.x, y: guides('thirds')[0] };
      return { point, target, grid: 'thirds', axes: 'y', distance: Math.abs(point.y - target.y) };
    }
    case 'axis':
    case 'thirdsLine':
    case 'goldenLine': {
      const grid = { axis: 'center', thirdsLine: 'thirds', goldenLine: 'golden' } as const;
      const target = { x: nearestGuide(point, grid[rule]).x, y: point.y };
      return { point, target, grid: grid[rule], axes: 'x', distance: Math.abs(point.x - target.x) };
    }
    default: {
      const target = nearestGuide(point, rule);
      return { point, target, grid: rule, axes: 'xy', distance: diagonal(point, target, frame) };
    }
  }
}

export function rankPortraits(
  entries: FramingEntry[],
  rule: PortraitRule,
  anchor: PortraitAnchor,
  farthest: boolean,
): { entry: FramingEntry; measure?: PortraitMeasure }[] {
  return entries
    .map((entry) => ({ entry, measure: portraitMeasure(entry, rule, anchor) }))
    .sort(({ measure: a }, { measure: b }) => {
      if (!a || !b) return Number(!!b) - Number(!!a);
      return farthest ? b.distance - a.distance : a.distance - b.distance;
    });
}
