import type { ResearchFilter } from '#lib/queries/photography.query.ts';

export type Scope = { period?: (typeof periods)[number]; from: string; to: string; filters: ResearchFilter[] };
export const allTime = (): Scope => ({ from: '', to: '', filters: [] });
export const sections = ['archive', 'habits', 'visual', 'custom', 'compare'] as const;
export type Section = (typeof sections)[number];
export const periods = ['allTime', 'month', 'halfYear', 'yearBack', 'thisYear', 'lastYear'] as const;
export function currentRange({ from, to, period, filters }: Scope) {
  return { ...(period ? dateRange(period) : { from, to }), filters };
}
export function dateRange(period: string, now = new Date()) {
  const date = (value: Date) =>
    [value.getFullYear(), String(value.getMonth() + 1).padStart(2, '0'), String(value.getDate()).padStart(2, '0')].join(
      '-',
    );
  if (period === 'allTime') return { from: '', to: '' };
  const year = now.getFullYear();
  if (period === 'thisYear') return { from: year + '-01-01', to: date(now) };
  if (period === 'lastYear') return { from: year - 1 + '-01-01', to: year - 1 + '-12-31' };
  const start = new Date(now);
  if (period === 'month') start.setDate(start.getDate() - 29);
  else {
    start.setDate(1);
    start.setMonth(start.getMonth() - (period === 'halfYear' ? 6 : 12));
    const lastDay = new Date(start.getFullYear(), start.getMonth() + 1, 0).getDate();
    start.setDate(Math.min(now.getDate(), lastDay) + 1);
  }
  return { from: date(start), to: date(now) };
}
export function categories(values?: Record<string, number>) {
  return Object.entries(values ?? {})
    .filter(([key]) => key !== '__missing')
    .sort((a, b) => b[1] - a[1]);
}
