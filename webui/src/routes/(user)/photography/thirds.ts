import { intersections, thirdLines, type Stats } from './visual.ts';

export const cohorts = ['total', 'favorites', 'high'] as const;
export type Cohort = (typeof cohorts)[number];
export type Pick = { field: string; bucket: string };
export const positions = [
  'topLeft',
  'topCenter',
  'topRight',
  'middleLeft',
  'center',
  'middleRight',
  'bottomLeft',
  'bottomCenter',
  'bottomRight',
];

export function frame(stats: Stats, metric: Cohort) {
  function group(field: string, keys: string[]) {
    const rows = stats.groups(field);
    const buckets = keys.map((bucket) => ({ field, bucket, n: rows.find((r) => r.bucket === bucket)?.[metric] ?? 0 }));
    let total = 0;
    for (const b of buckets) total += b.n;
    const primary = [...buckets].sort((a, b) => b.n - a.n)[0];
    return { field, buckets, total, primary };
  }
  const lines = thirdLines.map((field) => group(field, [...intersections[field], 'both', 'line', 'near', 'far']));
  const { buckets, total, primary } = group('placement', [...positions, 'transition']);
  const cells = buckets.slice(0, 9).map((b) => ({ ...b, share: total ? b.n / total : 0 }));
  const transition = buckets[9];
  const best = [...cells].sort((a, b) => b.n - a.n)[0];
  return { metric, lines, cells, transition, total, primary: best.n ? best : primary, best };
}
export type Frame = ReturnType<typeof frame>;
export function difference(all: Frame, other: Frame) {
  if (other.total < 20 || all.total < 20) return;
  const sorted = other.cells
    .map((d, i) => ({ ...d, delta: d.share - all.cells[i].share }))
    .filter((d) => d.n >= 5)
    .sort((a, b) => Math.abs(b.delta) - Math.abs(a.delta));
  return sorted.length > 0 && Math.abs(sorted[0].delta) >= 0.01 ? sorted[0] : undefined;
}
