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
  return points.some((p) => {
    const other = normalized(p);
    return other.x === x && other.y === y;
  });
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
    return { role: 'group', points: choice.points.filter((p) => !containsPoint([p], next)) };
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

// 位置按画面九宫格描述。手选点只匹配同一候选，不借用附近物体的明度数据。
export function region({ x, y }: Point) {
  return Math.min(2, Math.floor(y * 3)) * 3 + Math.min(2, Math.floor(x * 3));
}

export function objectAt(review: SubjectEntry['review'], point: Point) {
  return review.objects.findIndex((object) => containsPoint([point], object));
}

export function subjectLight(delta: number | null) {
  if (delta === null) return 'only';
  if (delta >= 10) return 'bright';
  return delta <= -10 ? 'dark' : 'close';
}

export function selectionHelp({ role, points }: SubjectChoice) {
  if (role === 'group') {
    if (points.length === 0) return 'choose_two';
    if (points.length === 1) return 'one_more';
    if (points.length === 8) return 'max_group';
  }
  if (role === 'single' && points.length === 0) return 'choose_one';
  return `${role}_help` as const;
}
