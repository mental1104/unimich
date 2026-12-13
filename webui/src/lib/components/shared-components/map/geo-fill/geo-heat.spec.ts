import { expect, test } from 'vitest';
import { frequentPlaces, heatBounds } from './geo-heat.ts';

test('keeps a world viewport explicit and wraps repeated map copies across the date line', () => {
  const latitudes = { south: -30, north: 48 };
  expect(heatBounds({ west: -380, east: 400, south: -92, north: 93 })).toEqual({
    west: -180,
    east: 180,
    south: -90,
    north: 90,
  });
  for (const west of [-550, -190, 170, 530]) {
    expect(heatBounds({ ...latitudes, west, east: west + 20 })).toEqual({ ...latitudes, west: 170, east: -170 });
  }
  expect(heatBounds({ ...latitudes, west: 10, east: 10 })).toBeUndefined();
  expect(heatBounds({ ...latitudes, west: NaN, east: 10 })).toBeUndefined();
});

test('only offers three distinct repeat locations, retaining real sample coordinates', () => {
  const locations = [121, 121.0003, 121.0032, 121.02, 121.04, 121.08].map((longitude, i) => ({
    latitude: 31,
    longitude,
    id: String(i),
    count: 6 - i,
  }));
  expect(frequentPlaces(locations)).toEqual([locations[0], locations[2], locations[3]]);
  expect(frequentPlaces(locations.slice(-1))).toEqual([]);
});
