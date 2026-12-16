import { getDirectoryPeople } from '#lib/queries/people-directory.ts';
import { getBaseUrl, type PersonResponseDto } from '@immich/sdk';

type Evidence = {
  from: string;
  to: string;
  kind: 'together' | 'near' | 'time';
  gapSeconds?: number;
  count: number;
  events: number;
  photo: string;
  other?: string;
};
type Pair = { key: string; a: string; b: string; score: number; facts: Evidence[]; confirmed: boolean };
export function pairKey(a: string, b: string) {
  return a < b ? a + ':' + b : b + ':' + a;
}
export async function directory() {
  const people = new Map<string, PersonResponseDto>();
  for (let page = 1; ; page++) {
    const before = people.size;
    const batch = await getDirectoryPeople({ page, size: 1000 });
    for (const p of batch.people) if (!p.isHidden) people.set(p.id, p);
    if (!batch.hasNextPage) return people;
    if (people.size === before) throw new Error('People pagination stalled');
  }
}
export async function evidence(signal: AbortSignal): Promise<Evidence[] | undefined> {
  const res = await fetch(getBaseUrl() + '/fork/people/graph', {
    credentials: 'include',
    cache: 'no-store',
    signal: AbortSignal.any([signal, AbortSignal.timeout(30_000)]),
  });
  if (res.status === 202) return;
  if (!res.ok) throw new Error('Graph unavailable');
  return res.json();
}
export function network(people: Map<string, PersonResponseDto>, facts: Evidence[], prefs: Record<string, string>) {
  const pairs = new Map<string, Pair>();
  function add(key: string, fact?: Evidence) {
    const [a, b] = key.split(':', 2);
    if (!people.has(a) || !people.has(b)) return;
    const pair: Pair = pairs.get(key) ?? { key, a, b, facts: [], score: 0, confirmed: prefs[key] === 'confirmed' };
    if (fact) {
      pair.facts.push(fact);
      pair.score += fact.events * (fact.kind === 'together' ? 5 : fact.kind === 'time' ? 0.4 : 1);
    }
    pairs.set(key, pair);
  }
  for (const f of facts) add(pairKey(f.from, f.to), f);
  for (const [key, value] of Object.entries(prefs)) if (value === 'confirmed') add(key);
  const links = [...pairs.values()]
    .filter((p) => prefs[p.key] !== 'rejected')
    .sort((a, b) => Number(b.confirmed) - Number(a.confirmed) || b.score - a.score);
  const adjacent = new Map<string, string[]>();
  for (const { a, b } of links) {
    for (const [from, to] of [
      [a, b],
      [b, a],
    ]) {
      const ids = adjacent.get(from) ?? [];
      ids.push(to);
      adjacent.set(from, ids);
    }
  }
  return { pairs, links, adjacent };
}

// 只在展示建议时读取小标题，每位邻居投一票。
export function suggestion(ids: string[], titles: Record<string, string>) {
  const votes = new Map<string, number>();
  for (const id of ids) {
    const title = titles[id];
    if (title) votes.set(title, (votes.get(title) ?? 0) + 1);
  }
  const [first, second] = [...votes].sort((a, b) => b[1] - a[1]);
  return first && first[1] !== second?.[1] ? first : undefined;
}
export function layout(graph: ReturnType<typeof network>, me: string, anchor: string, selected: string) {
  const ids = new Set<string>();
  function include(id: string) {
    if (id && id !== me && ids.size < 22) ids.add(id);
  }
  include(anchor);
  include(selected);
  for (const id of [anchor, me, selected]) for (const n of (graph.adjacent.get(id) ?? []).slice(0, 7)) include(n);
  for (const id of ids)
    for (const n of graph.adjacent.get(id) ?? []) {
      include(n);
      if (ids.size === 22) break;
    }
  if (!me && !anchor) for (const id of graph.adjacent.keys()) include(id);
  const nodes = new Map([[me, { id: me, x: 320, y: 320, r: 36 }]]);
  for (const [i, id] of [...ids].entries()) {
    const inner = i < 8;
    const angle = (inner ? i / Math.min(8, ids.size) : (i - 8) / (ids.size - 8) + 0.035) * Math.PI * 2 - Math.PI / 2;
    const radius = inner ? 146 : 265;
    nodes.set(id, { id, x: 320 + radius * Math.cos(angle), y: 320 + radius * Math.sin(angle), r: inner ? 25 : 20 });
  }
  const edges = [];
  for (const p of graph.links) {
    const a = nodes.get(p.a),
      b = nodes.get(p.b);
    if (!a || !b) continue;
    const dx = b.x - a.x,
      dy = b.y - a.y,
      d = Math.hypot(dx, dy);
    const start = (a.r + 9) / d,
      end = (b.r + 9) / d;
    const both = p.confirmed || p.facts.some((f) => f.kind === 'together');
    edges.push({
      ...p,
      x1: a.x + dx * start,
      y1: a.y + dy * start,
      x2: b.x - dx * end,
      y2: b.y - dy * end,
      backward: both || p.facts.some((f) => f.to === p.a),
      forward: both || p.facts.some((f) => f.to === p.b),
    });
  }
  return { nodes: [...nodes.values()], edges };
}
