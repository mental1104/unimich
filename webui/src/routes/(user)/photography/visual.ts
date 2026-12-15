import type { ResearchField, ResearchFilter } from '#lib/queries/photography.query.ts';
import type { aggregate } from './gear.ts';

export type Stats = ReturnType<typeof aggregate>;
export type Group = ReturnType<Stats['groups']>[number];
export const thirdLines = ['thirdLeft', 'thirdRight', 'thirdTop', 'thirdBottom'];
export const intersections: Record<string, string[]> = {
  thirdLeft: ['topLeft', 'bottomLeft'],
  thirdRight: ['topRight', 'bottomRight'],
  thirdTop: ['topLeft', 'topRight'],
  thirdBottom: ['bottomLeft', 'bottomRight'],
};
export const modes = ['all', 'favorites', 'overlay'] as const;
export type Mode = (typeof modes)[number];
export function selection(field: string, bucket: string): ResearchFilter[] {
  if (field !== 'position') return [{ field, bucket }];
  const [x, y] = bucket.split(':', 2);
  return [
    { field: 'subjectX', bucket: x },
    { field: 'subjectY', bucket: y },
  ];
}
export function compact(field: string, n: number) {
  if (field === 'shutter' && n > 0 && n < 1) return '1/' + Math.round(1 / n);
  if (field === 'aperture') return 'ƒ/' + n;
  return String(Number(n.toFixed(2)));
}
export function interval(field: ResearchField | undefined, key: string) {
  const edges = field?.edges;
  if (!field || !edges) return key;
  const n = Number(key),
    a = edges[n],
    b = edges[n + 1];
  if (a === undefined) return key;
  const unit = ['aperture', 'iso'].includes(field.id) ? '' : field.unit;
  const value = compact(field.id, a);
  const high = b === undefined ? '' : compact(field.id, b);
  return (
    (b === undefined
      ? '≥ ' + value
      : (a === 0 &&
            field.id !== 'ev' &&
            ![
              'marginLeft',
              'marginRight',
              'marginTop',
              'marginBottom',
              'thirdsLine',
              'thirds',
              'subjectArea',
              'bodyHeight',
              'spaceTop',
              'subjectDelta',
            ].includes(field.id)) ||
          a === -100
        ? '< ' + high
        : value + ' – <' + high) + (unit ? ' ' + unit : '')
  );
}
export function distribution(rows: Group[], field: string, definition: ResearchField | undefined, mode: Mode) {
  const valid = rows.find((r) => r.bucket === '__valid');
  const known = rows.filter((r) => r.bucket !== '__missing' && r.bucket !== '__valid');
  const total = valid?.total ?? known.reduce((n, r) => n + r.total, 0);
  const favorites = valid?.favorites ?? known.reduce((n, r) => n + r.favorites, 0);
  const map = new Map(known.map((r) => [r.bucket, r]));
  let keys = known.map((r) => r.bucket);
  if (thirdLines.includes(field)) keys = [...intersections[field], 'both', 'line', 'near', 'far'];
  else if (field === 'position' || field === 'coverage')
    keys = Array.from({ length: 100 }, (_, i) => (i % 10) + ':' + Math.floor(i / 10));
  else if (field === 'hour') keys = Array.from({ length: 24 }, (_, i) => String(i).padStart(2, '0'));
  else if (definition?.edges) keys = definition.edges.map((_, i) => String(i));
  else if (field === 'month') keys.sort();
  const bars = keys.map((bucket) => {
    const row = map.get(bucket);
    const all = total && row ? row.total / total : 0,
      liked = favorites && row ? row.favorites / favorites : 0;
    return { bucket, row, all, liked, value: mode === 'favorites' ? liked : all };
  });
  let peak = bars[0],
    max = 0;
  for (const b of bars) {
    if (b.value > peak.value) peak = b;
    max = Math.max(max, b.value, mode === 'overlay' ? b.liked : 0);
  }
  return { bars, peak, max, total, favorites };
}

export function sampleQuery(field: string, bucket: string, filters: ResearchFilter[], indexed = false) {
  return {
    x: field === 'position' ? 'subjectX' : field === 'coverage' ? 'outlineLine' : field,
    y: indexed ? 'shot' : field === 'position' ? 'subjectY' : '',
    filters: indexed ? [...filters, { field, bucket }] : filters,
    selection: indexed ? [] : selection(field, bucket),
    sort: 'typical',
    offset: 0,
    limit: 1,
    seed: '',
    evidence: true,
  };
}
