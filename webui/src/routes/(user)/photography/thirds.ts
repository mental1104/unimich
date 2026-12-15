import { intersections, thirdLines, type Stats } from './visual.ts';

export const cohorts = ['total', 'favorites', 'high'] as const;
export type Cohort = (typeof cohorts)[number];
export type Pick = { field: string; bucket: string };

export function frame(stats: Stats, metric: Cohort) {
  const cells = stats.groups('coverage');
  const tiles = cells.filter((c) => /^\d:\d$/.test(c.bucket) && c[metric]);
  const peak = Math.max(1, ...tiles.map((c) => c[metric]));
  const lines = thirdLines.map((field) => {
    const groups = stats.groups(field).filter((r) => r.bucket !== '__missing');
    const count = (bucket: string) => groups.find((r) => r.bucket === bucket)?.[metric] ?? 0;
    const total = groups.reduce((n, r) => n + r[metric], 0);
    const buckets = [...intersections[field], 'both', 'line', 'near', 'far'].map((bucket) => ({
      field,
      bucket,
      n: count(bucket),
    }));
    return { field, total, buckets };
  });
  // 每个交点只从一条竖线取数，含同一竖线上两个交点都覆盖的照片。
  const dots = lines.slice(0, 2).flatMap(({ buckets, total }) =>
    buckets.slice(0, 2).map((b) => {
      const n = b.n + buckets[2].n;
      return { ...b, n, total, share: total ? n / total : 0, pick: b.n ? b : buckets[2] };
    }),
  );
  const best = [...dots].sort((a, b) => b.share - a.share)[0];
  const primary = best.n ? best.pick : [...lines[0].buckets].sort((a, b) => b.n - a.n)[0];
  return { metric, tiles, peak, lines, dots, best, primary, total: lines[0].total };
}
export type Frame = ReturnType<typeof frame>;
export function difference(all: Frame, other: Frame) {
  if (other.total < 20 || all.total < 20) return;
  const sorted = other.dots
    .map((d, i) => ({ ...d, delta: d.share - all.dots[i].share }))
    .filter((d) => d.n >= 5)
    .sort((a, b) => Math.abs(b.delta) - Math.abs(a.delta));
  return sorted.length > 0 && Math.abs(sorted[0].delta) >= 0.01 ? sorted[0] : undefined;
}
