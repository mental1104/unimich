import type { Photo } from './catalog.ts';

export const albums = [
  { name: '湖畔与远山', keys: ['L2', 'L6'], land: true },
  { name: '逆光人像', keys: ['P2', 'P7'], land: false },
  { name: '旅途中的人', keys: ['M13', 'P8', 'M5'], land: false },
];
export const goals = ['同场景选片', '构图复盘'];
export type Job = { results: Record<string, string>; note: string; closed: boolean };
export function emptyJob(): Job {
  return { results: {}, note: '', closed: false };
}
export function units(photos: Photo[], album: number, goal: number) {
  const groups = albums[album].keys.map((key) => photos.filter((p) => p.key === key));
  return goal === 0
    ? groups.filter((g) => g.length > 1)
    : groups
        .flat()
        .filter((p) => (albums[album].land ? p.land.some((x) => x >= 0) : Number.isSafeInteger(p.balance)))
        .map((p) => [p]);
}
export function progress(items: Photo[][], job: Job) {
  const pending = items.filter((g) => !Object.hasOwn(job.results, g[0].id));
  const done = items.length - pending.length;
  const ready = items.length > 0 && pending.length === 0;
  const closed = ready && job.closed;
  return { pending, done, ready, closed, status: closed ? '已完成' : ready ? '待收尾' : done ? '进行中' : '未开始' };
}
