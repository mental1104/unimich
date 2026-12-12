import type { Feature, FeatureCollection, MultiPolygon, Polygon } from 'geojson';
import { assignCities } from './city-coverage.ts';

export const cityScale = [
  { minimum: 1, color: '#49c7bd' },
  { minimum: 100, color: '#179edb' },
  { minimum: 1000, color: '#2560ee' },
  { minimum: 5000, color: '#6541db' },
  { minimum: 10_000, color: '#b42cb9' },
  { minimum: 30_000, color: '#ed2463' },
] as const;

interface Area {
  code: string;
  name: string;
  nameEn: string;
  center: [number, number];
}

type VisitedCity = Area & { index: number; count: number; color: string };
export type CityFeature = Feature<Polygon | MultiPolygon, VisitedCity>;
export interface CityMapResult {
  cities: FeatureCollection<Polygon | MultiPolygon, VisitedCity>;
  membership: Int32Array;
  unmatched: number;
}

// 每个标记只对应一个原始区划下标，排序或裁切图层都不会改变选中的成员。
export function buildCityMap(
  boundaries: FeatureCollection<Polygon | MultiPolygon, Area>,
  coordinates: Float64Array,
): CityMapResult {
  const membership = assignCities(boundaries, coordinates);
  const counts = new Uint32Array(boundaries.features.length);
  let unmatched = 0;
  for (const index of membership) {
    if (index < 0) unmatched++;
    else counts[index]++;
  }
  const features: CityFeature[] = [];
  for (const [index, count] of counts.entries()) {
    if (!count) continue;
    const feature = boundaries.features[index];
    const color = cityScale.findLast(({ minimum }) => count >= minimum)!.color;
    features.push({ ...feature, id: index + 1, properties: { ...feature.properties, index, count, color } });
  }
  features.sort((a, b) => b.properties.count - a.properties.count);
  return { cities: { type: 'FeatureCollection', features }, membership, unmatched };
}
