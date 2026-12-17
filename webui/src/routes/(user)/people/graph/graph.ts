import { getDirectoryPeople } from '#lib/queries/people-directory.ts';
import { browsePreferences } from '#lib/utils/browse-preferences.ts';
import { encodeRatings } from '#lib/utils/browse-ratings.ts';
import { getBaseUrl, type PersonResponseDto } from '@immich/sdk';

export type Evidence = {
  days?: number;
  nearbyDays?: number;
  from: string;
  to: string;
  kind: 'together' | 'near' | 'time';
  gapSeconds?: number;
  count: number;
  events: number;
  photo: string;
  other?: string;
};
type Pair = { key: string; a: string; b: string; score: number; mutual: number; facts: Evidence[]; confirmed: boolean };
export function pairKey(a: string, b: string) {
  return a < b ? a + ':' + b : b + ':' + a;
}
export async function directory(ratings: string | null) {
  const filter = encodeRatings(browsePreferences('people').ratings(ratings));
  const people = new Map<string, PersonResponseDto>();
  for (let page = 1; ; page++) {
    const before = people.size;
    const batch = await getDirectoryPeople({ page, size: 1000, ratings: filter });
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
    const pair: Pair = pairs.get(key) ?? {
      key,
      a,
      b,
      facts: [],
      score: 0,
      mutual: 0,
      confirmed: prefs[key] === 'confirmed',
    };
    if (fact) {
      pair.facts.push(fact);
      pair.score +=
        (fact.events + Math.max(0, (fact.days ?? 1) - 1) * 0.75 + (fact.nearbyDays ?? 0) * 0.5) *
        (fact.kind === 'together' ? 5 : fact.kind === 'time' ? 0.4 : 1);
    }
    pairs.set(key, pair);
  }
  for (const f of facts) add(pairKey(f.from, f.to), f);
  for (const [key, value] of Object.entries(prefs)) if (value === 'confirmed') add(key);
  // 只将合照或人工确认作为共同联系的依据，避免弱证据相互放大。
  const strong = new Map<string, Set<string>>();
  for (const p of pairs.values()) {
    if (prefs[p.key] === 'rejected' || (!p.confirmed && p.facts.every((f) => f.kind !== 'together'))) continue;
    for (const [a, b] of [
      [p.a, p.b],
      [p.b, p.a],
    ]) {
      const set = strong.get(a) ?? new Set<string>();
      set.add(b);
      strong.set(a, set);
    }
  }
  for (const p of pairs.values()) {
    const other = strong.get(p.b);
    if (other) for (const n of strong.get(p.a) ?? []) if (other.has(n)) p.mutual++;
    p.score += Math.min(2, p.mutual * 0.35);
  }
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

// 与画布使用相同的强度门槛，已拒绝的关系在 network 中已移除。
export function commonNeighbors(graph: ReturnType<typeof network>, picked: string[], minScore: number) {
  const nodes = new Set<string>();
  const edges = new Set<string>();
  if (picked.length === 2 || picked.length === 3) {
    const [a, b] = picked;
    const other = new Set(graph.adjacent.get(b));
    for (const id of graph.adjacent.get(a) ?? []) {
      if (picked.length === 3 && id !== picked[2]) continue;
      if (id === a || id === b || !other.has(id)) continue;
      const left = graph.pairs.get(pairKey(a, id));
      const right = graph.pairs.get(pairKey(b, id));
      if (
        !left?.facts.length ||
        !right?.facts.length ||
        (!left.confirmed && left.score < minScore) ||
        (!right.confirmed && right.score < minScore)
      )
        continue;
      nodes.add(id);
      edges.add(left.key);
      edges.add(right.key);
    }
  }
  return { nodes, edges };
}

export function layout(
  graph: ReturnType<typeof network>,
  anchor: string,
  selected: string,
  minScore: number,
  depth: number,
  extra: Iterable<string> = [],
) {
  const eligible = graph.links.filter((p) => p.confirmed || p.score >= minScore);
  const ids = new Set<string>();
  const parents = new Set<string>();

  for (const p of eligible) {
    if (p.a !== anchor && p.b !== anchor) continue;
    const n = p.a === anchor ? p.b : p.a;
    parents.add(p.key);
    if (n !== anchor) ids.add(n);
  }
  const direct = ids.size;
  if (depth === 2) {
    const first = new Set(ids);
    for (const p of eligible) {
      const n = first.has(p.a) ? p.b : first.has(p.b) ? p.a : '';
      if (!n || n === anchor || ids.has(n)) {
        continue;
      }

      ids.add(n);
      parents.add(p.key);
    }
  }
  if (selected && selected !== anchor) ids.add(selected);
  for (const id of extra) if (id !== anchor) ids.add(id);
  const nodes = new Map([[anchor, { id: anchor, x: 0, y: 0, r: 35 }]]);
  let ring = 0,
    slot = 0,
    capacity = 0;
  for (const [index, id] of [...ids].entries()) {
    if (slot >= capacity) {
      ring++;
      slot = 0;
      capacity = Math.min(ids.size - index, ring === 1 ? 8 : 14 + (ring - 2) * 7);
    }
    const angle = 2 * Math.PI * (slot++ / capacity + ring * 0.063) - Math.PI / 2;
    const radius = ring === 1 ? 135 : 245 + 100 * (ring - 2);
    nodes.set(id, { id, x: radius * Math.cos(angle), y: radius * Math.sin(angle), r: ring === 1 ? 26 : 21 });
  }
  const links = graph.links.filter(
    (p) =>
      nodes.has(p.a) && nodes.has(p.b) && (p.confirmed || p.score >= minScore || p.key === pairKey(anchor, selected)),
  );
  return { nodes, links, parents, anchor, direct, radius: ring <= 1 ? 190 : 300 + 100 * (ring - 2) };
}

// 全局布局只依赖当前可见人物和关系证据。限制每人的投票邻居，避免大型合照淹没稳定的小群体。
export function world(graph: ReturnType<typeof network>, people: Map<string, PersonResponseDto>, minScore: number) {
  const links = graph.links.filter((p) => p.confirmed || p.score >= minScore);
  const neighbors = new Map<string, Map<string, number>>();
  function connect(a: string, b: string, weight: number) {
    const votes = neighbors.get(a) ?? new Map<string, number>();
    if (votes.size < 6) votes.set(b, weight);
    neighbors.set(a, votes);
  }
  for (const p of links) {
    const weight = Math.log1p(p.score) + (p.confirmed ? 5 : 0);
    connect(p.a, p.b, weight);
    connect(p.b, p.a, weight);
  }
  const ids = [...neighbors.keys()];
  const labels = new Map(ids.map((id) => [id, id]));
  // 按权重传播标签，轮数有界，缩放、平移与选中不重新聚类。
  for (let pass = 0; pass < 8; pass++) {
    let changed = false;
    for (const id of ids) {
      const votes = new Map<string, number>();
      for (const [other, weight] of neighbors.get(id)!) {
        const label = labels.get(other)!;
        votes.set(label, (votes.get(label) ?? 0) + weight);
      }
      const current = labels.get(id)!;
      let best = current;
      for (const [label, score] of votes) if (score > (votes.get(best) ?? 0)) best = label;
      if (best === current) {
        continue;
      }

      labels.set(id, best);
      changed = true;
    }
    if (!changed) break;
  }
  const groups = new Map<string, string[]>();
  for (const [id, label] of labels) {
    const members = groups.get(label) ?? [];
    members.push(id);
    groups.set(label, members);
  }
  const nodes = new Map<string, { id: string; x: number; y: number; r: number }>();
  // 群内按黄金角排布，按大小将群落装入互不相交的同心带。
  const turn = Math.PI * (3 - Math.sqrt(5));
  let extent = 0,
    orbit = 0,
    angle = 0;
  for (const members of [...groups.values()].sort((a, b) => b.length - a.length)) {
    const size = 72 * Math.sqrt(members.length - 1) + 46;
    if (extent && (!orbit || angle + 2 * Math.asin(size / orbit) > 2 * Math.PI)) {
      orbit = extent + size;
      angle = 0;
    }
    const half = orbit ? Math.asin(size / orbit) : Math.PI;
    const x = orbit * Math.cos(angle + half),
      y = orbit * Math.sin(angle + half);
    angle += 2 * half;
    extent = Math.max(extent, orbit + size);
    for (const [i, id] of members.entries()) {
      const d = 72 * Math.sqrt(i);
      nodes.set(id, { id, x: x + d * Math.cos(turn * i), y: y + d * Math.sin(turn * i), r: i === 0 ? 24 : 18 });
    }
  }
  // 没有通过强度筛选的独立人物保留在外围，不为其虚构连线。
  const loose = [...people.keys()].filter((id) => !neighbors.has(id));
  for (let index = 0; index < loose.length;) {
    extent += 68;
    const count = Math.min(loose.length - index, Math.floor((2 * Math.PI * extent) / 60));
    for (let i = 0; i < count; i++) {
      const id = loose[index++];
      const a = (2 * Math.PI * i) / count;
      nodes.set(id, { id, x: extent * Math.cos(a), y: extent * Math.sin(a), r: 16 });
    }
  }
  return { nodes, links, parents: new Set<string>(), anchor: '', direct: 0, radius: extent + 35 };
}

// 缩到全景时为固定中心留出空间，内圈不能被本人头像遮住。
export function scaledRadius(radius: number, zoom: number) {
  return radius * zoom + Math.max(0, 1 - zoom) * 66 * Math.max(0, 1 - radius / 2000);
}
export function project(
  chart: ReturnType<typeof layout>,
  selected: string,
  zoom: number,
  x: number,
  y: number,
  aspect = 1,
  highlights?: Set<string>,
  direct?: Pair,
) {
  const center = chart.anchor;
  const nodes = new Map<string, { id: string; x: number; y: number; r: number }>();
  for (const n of chart.nodes.values()) {
    const radius = Math.hypot(n.x, n.y);
    const scale = center && radius ? scaledRadius(radius, zoom) / radius : zoom;
    const dx = x + n.x * scale,
      dy = y + n.y * scale;
    const r = center
      ? n.id === center
        ? n.r
        : n.r * Math.min(1.36, Math.sqrt(zoom), zoom * 1.55)
      : n.r * Math.min(1.4, zoom);
    if (
      n.id !== center &&
      ((center && radius * scale < r + 44) || Math.abs(dx) > 320 * aspect + r / 2 || Math.abs(dy) > 320 + r / 2)
    )
      continue;
    nodes.set(n.id, { id: n.id, x: 320 + dx, y: 320 + dy, r });
  }
  const edges = [];
  const connected = new Set<string>();
  // 选中两人时保留其已有连线，最后绘制，优先接收交叉点上的点击。
  const links = direct ? [...chart.links.filter((link) => link.key !== direct.key), direct] : chart.links;
  for (const p of links) {
    const a = nodes.get(p.a),
      b = nodes.get(p.b);
    if (!a || !b) continue;
    const dx = b.x - a.x,
      dy = b.y - a.y,
      d = Math.hypot(dx, dy);
    if (d <= a.r + b.r + (center ? 2 : 0)) continue;
    // 已按确认状态和强度排序。除主干和选中关系外，每人补一条最强的可见横向联系。
    if (!chart.parents.has(p.key) && p.a !== chart.anchor && p.b !== chart.anchor) {
      if (
        p !== direct &&
        !highlights?.has(p.key) &&
        !p.confirmed &&
        p.a !== selected &&
        p.b !== selected &&
        connected.has(p.a) &&
        connected.has(p.b)
      )
        continue;
      connected.add(p.a);
      connected.add(p.b);
    }
    const inset = Math.min(center ? 6 : 4 * zoom, (d - a.r - b.r) / 3);
    const start = (a.r + inset) / d,
      end = (b.r + inset) / d;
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
  if (highlights?.size) {
    const priority = (key: string) => (key === direct?.key ? 2 : Number(highlights.has(key)));
    edges.sort((a, b) => priority(a.key) - priority(b.key));
  }
  return { nodes: [...nodes.values()], edges };
}
