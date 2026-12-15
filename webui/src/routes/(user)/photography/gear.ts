import type { Counts, Report } from '#lib/queries/photography.query.ts';

const empty = (): Counts => ({ total: 0, favorites: 0, rated: 0, high: 0 });
function add(a: Counts, b: Counts) {
  a.total += b.total;
  a.favorites += b.favorites;
  a.rated += b.rated;
  a.high += b.high;
}
export function aggregate(report: Report | undefined, model: string, year: string) {
  const days = new Set<string>(),
    years = new Set<string>(),
    sum = empty();
  const tables = new Map<string, Map<string, Counts>>();
  for (const [key, body] of Object.entries(report?.reports ?? {})) {
    for (const [date, data] of Object.entries(body.years)) {
      years.add(date);
      if ((model && model !== key) || (year && year !== date)) continue;
      for (const day of Object.keys(data.days)) days.add(day);
      for (const [field, rows] of Object.entries(data.rows)) {
        const table = tables.get(field) ?? new Map<string, Counts>();
        tables.set(field, table);
        for (const [bucket, values] of Object.entries(rows)) {
          const row = table.get(bucket) ?? empty();
          add(row, values);
          table.set(bucket, row);
          if (field === 'camera') add(sum, values);
        }
      }
    }
  }
  function groups(field: string) {
    return [...(tables.get(field) ?? [])]
      .map(([bucket, c]) => ({
        bucket,
        ...c,
        lift: sum.favorites ? (c.favorites * sum.total) / (sum.favorites * c.total) : 0,
      }))
      .sort((a, b) => (field === 'month' ? b.bucket.localeCompare(a.bucket) : b.total - a.total));
  }
  return { days: days.size, years: [...years].sort().reverse(), sum, groups };
}
export function percentage(value: number, total: number) {
  return total ? ((100 * value) / total).toFixed(1).replace(/\.0$/, '') + '%' : '—';
}
