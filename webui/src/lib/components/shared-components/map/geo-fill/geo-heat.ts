import type { GeoHeatBounds, GeoHeatPoint } from '#lib/queries/geo-fill.query.ts';
import { metres, validPoint } from './geo-fill.ts';

function longitude(value: number) {
  return value >= -180 && value <= 180 ? value : ((((value + 180) % 360) + 360) % 360) - 180;
}

// MapLibre 可连续平移多个世界，跨日界线的窗口以 west > east 传给接口。
export function heatBounds({ west, south, east, north }: GeoHeatBounds): GeoHeatBounds | undefined {
  south = Math.max(-90, south);
  north = Math.min(90, north);
  if ([west, south, east, north].some((n) => !Number.isFinite(n)) || north <= south || east === west) return;
  if (east - west >= 360) return { west: -180, south, east: 180, north };
  return { west: longitude(west), south, east: longitude(east), north };
}

// 同一处建筑附近可能有多个相邻网格，保留拍摄次数最多的真实照片供选取。
export function frequentPlaces(points: GeoHeatPoint[]) {
  const result: GeoHeatPoint[] = [];
  for (const p of points) {
    if (p.count < 2 || !validPoint(p) || result.some((other) => metres(p, other) < 75)) continue;
    result.push(p);
    if (result.length === 3) break;
  }
  return result;
}
