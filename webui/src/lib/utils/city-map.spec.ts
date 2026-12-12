import { expect, test } from 'vitest';
import { buildCityMap, cityScale } from './city-map.ts';

test('assigns each city its own shade and preserves original membership after sorting', () => {
  const totals = [1, 99, 100, 999, 1000, 4999, 5000, 9999, 10_000, 29_999, 30_000, 0];
  const features = totals.map((_, x) => ({
    type: 'Feature' as const,
    properties: { name: String(x), nameEn: String(x), code: String(x), center: [x + 0.5, 0.5] as [number, number] },
    geometry: {
      type: 'Polygon' as const,
      coordinates: [
        [
          [x, 0],
          [x + 1, 0],
          [x + 1, 1],
          [x, 1],
          [x, 0],
        ],
      ],
    },
  }));
  const coords = totals.flatMap((count, x) => Array.from({ length: count }, () => [x + 0.5, 0.5]).flat());
  const result = buildCityMap({ type: 'FeatureCollection', features }, new Float64Array([...coords, 50, 50]));
  expect(result.cities.features.map(({ properties }) => properties.count)).toEqual(totals.slice(0, -1).reverse());
  for (const { properties } of result.cities.features) {
    expect(properties.color).toBe(cityScale[Math.floor(properties.index / 2)].color);
  }
  expect(result.membership[0]).toBe(0);
  expect(result.membership.at(-2)).toBe(10);
  expect(result.membership.at(-1)).toBe(-1);
  expect(result.unmatched).toBe(1);
});
