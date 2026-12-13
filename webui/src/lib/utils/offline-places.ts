import type { LocationContext } from '#lib/utils/localized-location.ts';
import type { Circle } from '#lib/utils/travel-filter.ts';

export type Position = { latitude: number; longitude: number };
export type PlaceContext = LocationContext & { latitude?: number | null; longitude?: number | null };
export type PlaceLabel = { title: string; subtitle: string };
export type PersonalPlace = Position & { name: string; radius: number };
export interface County {
  code: string;
  name: string;
  province: string;
  city: string;
  bbox: [number, number, number, number];
  center: [number, number];
}
export type Landmark = Position & {
  name: string;
  aliases?: string[];
  category?: string;
  radius?: number;
  city?: string;
};
export type PlaceChoice = Position &
  PlaceLabel & {
    kind: 'personal' | 'county' | 'landmark';
    radius: number;
  };

export function hasCoordinates(point: PlaceContext): point is Position & LocationContext {
  const { latitude, longitude } = point;
  return (
    typeof latitude === 'number' &&
    typeof longitude === 'number' &&
    Math.abs(latitude) <= 90 &&
    Math.abs(longitude) <= 180 &&
    (latitude !== 0 || longitude !== 0)
  );
}

export function distanceMeters(a: Position, b: Position) {
  const rad = Math.PI / 180;
  const h =
    Math.sin(((b.latitude - a.latitude) * rad) / 2) ** 2 +
    Math.cos(a.latitude * rad) * Math.cos(b.latitude * rad) * Math.sin(((b.longitude - a.longitude) * rad) / 2) ** 2;
  return 12_742_000 * Math.asin(Math.min(1, Math.sqrt(h)));
}

export function personalMatch(point: Position, places: PersonalPlace[]) {
  let distance = Infinity;
  let match: PersonalPlace | undefined;
  for (const place of places) {
    const d = distanceMeters(point, place);
    if (!(d <= place.radius && d < distance)) {
      continue;
    }

    distance = d;
    match = place;
  }
  return match;
}

export function readPersonal(raw: string | null): PersonalPlace[] {
  if (!raw) return [];
  const values: unknown = JSON.parse(raw);
  if (!Array.isArray(values)) throw new TypeError('Invalid place list');
  return values.filter(
    (p): p is PersonalPlace =>
      p &&
      typeof p.name === 'string' &&
      p.name.trim().length > 0 &&
      p.name.length <= 64 &&
      Number.isSafeInteger(p.radius) &&
      p.radius >= 10 &&
      p.radius <= 5000 &&
      hasCoordinates(p),
  );
}

export function combine(...parts: (string | null | undefined)[]) {
  return [...new Set(parts.filter(Boolean))].join(' · ');
}

export function placeLabel(title: string | undefined, county: County | undefined, fallback: string[]): PlaceLabel {
  const parts = county ? [county.name, county.city, county.province] : fallback.filter(Boolean);
  const primary = title || parts[0] || '';
  const context = county ? [county.province, county.city, county.name] : parts;
  return { title: primary, subtitle: combine(...context.filter((part) => part !== primary)) };
}

export function normalizedName(name: string) {
  return name
    .normalize('NFKD')
    .replaceAll(/\p{M}|\s|[·•，,、]/gu, '')
    .toLowerCase();
}

export function searchCircle(choice: PlaceChoice): Circle {
  return [choice.latitude, choice.longitude, choice.radius];
}

export class CountyCatalog {
  private cells = new Map<number, County[]>();
  readonly byCode = new Map<string, County>();

  constructor(readonly items: County[]) {
    for (const county of items) {
      this.byCode.set(county.code, county);
      const [west, south, east, north] = county.bbox;
      for (let y = Math.floor(south); y <= north; y++)
        for (let x = Math.floor(west); x <= east; x++) {
          const id = y * 360 + x;
          const cell = this.cells.get(id) ?? [];
          cell.push(county);
          this.cells.set(id, cell);
        }
    }
  }

  candidates({ latitude, longitude }: Position) {
    const candidates = this.cells.get(Math.floor(latitude) * 360 + Math.floor(longitude)) ?? [];
    return candidates.filter(
      ({ bbox: [w, s, e, n] }) => longitude >= w && longitude <= e && latitude >= s && latitude <= n,
    );
  }
}

// 兴趣点只表示附近，不能替代行政区边界。索引按经纬度分格，避免每次移动都遍历全库。
export class LandmarkCatalog {
  private cells = new Map<number, Landmark[]>();
  constructor(readonly items: Landmark[]) {
    for (const p of items) {
      const id = this.cell(p.latitude, p.longitude);
      const cell = this.cells.get(id) ?? [];
      cell.push(p);
      this.cells.set(id, cell);
    }
  }
  private cell(lat: number, lon: number) {
    return Math.floor(lat * 10) * 3600 + Math.floor(lon * 10);
  }
  nearby(point: Position, accept: (candidate: Landmark) => boolean) {
    let best = Infinity;
    let result: Landmark | undefined;
    const id = this.cell(point.latitude, point.longitude);
    for (let y = -1; y <= 1; y++)
      for (let x = -1; x <= 1; x++) {
        for (const candidate of this.cells.get(id + y * 3600 + x) ?? []) {
          const d = distanceMeters(candidate, point);
          if (!(d <= Math.min(candidate.radius ?? 120, 5000) && d < best && accept(candidate))) {
            continue;
          }

          result = candidate;
          best = d;
        }
      }
    return result;
  }
}

export function searchable(counties: County[], landmarks: Landmark[], personal: PersonalPlace[]) {
  const entries: { choice: PlaceChoice; title: string; text: string; aliases: string[] }[] = [];
  const add = (choice: PlaceChoice, aliases: string[] = []) => {
    const title = normalizedName(choice.title);
    entries.push({
      choice,
      title,
      aliases: aliases.map((alias) => normalizedName(alias)),
      text: normalizedName(choice.subtitle + choice.title),
    });
  };
  for (const p of personal) add({ ...p, kind: 'personal', title: p.name, subtitle: '' });
  for (const p of landmarks)
    add(
      {
        kind: 'landmark',
        latitude: p.latitude,
        longitude: p.longitude,
        title: p.name,
        subtitle: combine(p.city, p.category),
        radius: p.radius ?? 120,
      },
      p.aliases,
    );
  for (const c of counties) {
    const [longitude, latitude] = c.center;
    add({ kind: 'county', latitude, longitude, title: c.name, subtitle: combine(c.province, c.city), radius: 5000 });
  }
  return (query: string, limit: number) => {
    const term = normalizedName(query);
    if (!term) return [];
    const ranks: PlaceChoice[][] = [[], [], [], []];
    for (const { title, aliases, text, choice } of entries) {
      if (choice.kind !== 'personal' && term.length < 2) continue;
      const rank =
        title === term || aliases.includes(term)
          ? 0
          : title.startsWith(term)
            ? 1
            : title.includes(term) || aliases.some((alias) => alias.includes(term))
              ? 2
              : text.includes(term)
                ? 3
                : -1;
      if (rank >= 0 && ranks[rank].length < limit) ranks[rank].push(choice);
    }
    return ranks.flat().slice(0, limit);
  };
}
