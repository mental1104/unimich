import type { SubjectChoice, SubjectEntry, SubjectRole } from '#lib/queries/framing.query.ts';
import type { Point } from '#lib/utils/container-utils.ts';

export const reviewTopics = ['subjects', 'lighting', 'scenes'] as const;
export type ReviewTopic = (typeof reviewTopics)[number];

// 同一组可能被分页切断。重新出现的资产只保留最新摘要，缺少版本的照片不能参与比较。
export function reviewTiles(items: SubjectEntry[], scenes: boolean) {
  const byId = new Map(items.map((entry) => [entry.id, entry]));
  const groups = new Map<string, SubjectEntry[]>();
  for (const entry of byId.values()) {
    const key = scenes ? entry.scene : entry.id;
    if (!entry.id || !entry.version || !key) continue;
    const group = groups.get(key);
    if (group) group.push(entry);
    else groups.set(key, [entry]);
  }
  return [...groups.values()].filter((group) => !scenes || group.length >= 2);
}

export function hasHeat({ a50, spots }: SubjectEntry['review']) {
  return a50 < 100 || spots.length > 0;
}

export function normalized({ x, y }: Point): Point {
  const coordinate = (n: number) => Math.round(Math.max(0, Math.min(1, n)) * 10_000) / 10_000;
  return { x: coordinate(x), y: coordinate(y) };
}

export function containsPoint(points: Point[], point: Point) {
  const { x, y } = normalized(point);
  return points.some((p) => p.x === x && p.y === y);
}

export function suggested({ role, picks, objects, spots }: SubjectEntry['review']): SubjectChoice {
  const points: Point[] = [];
  if (role === 'group' || role === 'single') {
    const candidates = picks.map((index) => objects[index]).filter(Boolean);
    for (const point of candidates.length > 0 ? candidates : spots) {
      if (!containsPoint(points, point)) points.push(normalized(point));
      if (role === 'single') break;
    }
  }
  return { role, points };
}

export function switchRole(choice: SubjectChoice, role: SubjectRole): SubjectChoice {
  const points = role === 'single' ? choice.points.slice(0, 1) : role === 'group' ? choice.points : [];
  return { role, points };
}

export function togglePoint(choice: SubjectChoice, point: Point): SubjectChoice {
  const next = normalized(point);
  if (choice.role !== 'group') return { role: 'single', points: [next] };
  if (containsPoint(choice.points, next))
    return { role: 'group', points: choice.points.filter((p) => p.x !== next.x || p.y !== next.y) };
  if (choice.points.length === 8) return choice;
  return { role: 'group', points: [...choice.points, next] };
}

export function validChoice({ role, points }: SubjectChoice) {
  return role === 'single'
    ? points.length === 1
    : role === 'group'
      ? points.length >= 2 && points.length <= 8
      : points.length === 0;
}

export function measure(value: number) {
  return String(Math.round(value * 10) / 10);
}

export function bandValues({ bands }: SubjectEntry['review']) {
  return bands.map((band) => measure(band)).join(' · ');
}
