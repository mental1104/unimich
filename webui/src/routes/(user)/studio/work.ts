import type { SceneStackGroup } from '#lib/queries/scene-stack.query.ts';

export type Work = { results: Record<string, string>; note: string; closed: boolean; count: number };
export type Item = { key: string; ids: string[] };
export function empty(): Work {
  return { results: {}, note: '', closed: false, count: 0 };
}
export function groupsFor(ids: string[], groups: SceneStackGroup[]): Item[] {
  const allowed = new Set(ids);
  const used = new Set<string>();
  const items: Item[] = [];
  for (const group of groups) {
    const members = [...new Set(group.members)];
    if (members.length < 2 || members.some((id) => !allowed.has(id) || used.has(id))) continue;
    for (const id of members) used.add(id);
    items.push({ key: [...members].sort().join(','), ids: members });
  }
  return items;
}
export function progress(items: Item[], work: Work) {
  const pending = items.filter(({ key, ids }) => work.results[key] !== 'skip' && !ids.includes(work.results[key]));
  const done = items.length - pending.length;
  const ready = items.length > 0 && pending.length === 0;
  return {
    pending,
    done,
    ready,
    changed: work.closed && (!ready || items.length !== work.count),
    status: work.closed ? 'done' : ready ? 'ready' : done ? 'active' : 'idle',
  } as const;
}
