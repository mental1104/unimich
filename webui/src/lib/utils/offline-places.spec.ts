import { describe, expect, test } from 'vitest';
import { boundaryLookup, type CityBoundaries } from './city-coverage.ts';
import {
  CountyCatalog,
  LandmarkCatalog,
  combine,
  hasCoordinates,
  personalMatch,
  placeLabel,
  readPersonal,
  searchCircle,
  searchable,
  type County,
} from './offline-places.ts';

// 两个省沿对角线接壤，包围框完全重叠，单靠最近点或包围框都会选错。
const east: County = {
  code: '990101',
  province: '东省',
  city: '山城市',
  name: '青石县',
  bbox: [100, 30, 101, 31],
  center: [100.8, 30.2],
};
const west: County = {
  ...east,
  code: '980202',
  province: '西省',
  city: '河城市',
  name: '青石县',
  center: [100.2, 30.8],
};
const boundaries: CityBoundaries = {
  type: 'FeatureCollection',
  features: [
    {
      type: 'Feature',
      properties: east,
      geometry: {
        type: 'Polygon',
        coordinates: [
          [
            [100, 30],
            [101, 30],
            [101, 31],
            [100, 30],
          ],
        ],
      },
    },
    {
      type: 'Feature',
      properties: west,
      geometry: {
        type: 'Polygon',
        coordinates: [
          [
            [100, 30],
            [101, 31],
            [100, 31],
            [100, 30],
          ],
        ],
      },
    },
  ],
};
const point = { longitude: 100.5, latitude: 30.4999 };
const home = { ...point, name: '家', radius: 50 };

describe('offline location lookup', () => {
  test('uses the containing polygon with a stable shared edge and no match outside coverage', () => {
    const counties = new CountyCatalog([west, east]);
    expect(counties.candidates(point)).toEqual([west, east]);
    expect(counties.candidates({ ...point, longitude: 101.01 })).toEqual([]);
    const find = boundaryLookup(boundaries);
    const index = find(point.longitude, point.latitude);
    expect(counties.byCode.get(boundaries.features[index].properties.code)).toEqual(east);
    expect(find(100.5, 30.5001)).toBe(1);
    expect(find(100.5, 30.5)).toBe(0);
    expect(find(101.01, 30.5)).toBe(-1);
    expect(find(30.5, 100.5)).toBe(-1);
  });

  test('rejects a closer landmark across the border and finds a nearby one in an adjacent grid cell', () => {
    const find = boundaryLookup(boundaries);
    const across = { ...point, name: '西站', latitude: 30.5001 };
    const same = { ...point, name: '东站', longitude: 100.4999, latitude: 30.4995 };
    const far = { ...point, name: '北站', longitude: 100.502 };
    const catalog = new LandmarkCatalog([far, same, across]);
    expect(catalog.nearby(point, () => true)).toEqual(across);
    expect(catalog.nearby(point, (p) => find(p.longitude, p.latitude) === 0)).toEqual(same);
    expect(new LandmarkCatalog([far]).nearby(point, () => true)).toBeUndefined();
    expect(new LandmarkCatalog([{ ...same, radius: 10 }]).nearby(point, () => true)).toBeUndefined();
  });

  test('rejects missing, non-finite, out-of-range and placeholder coordinates while preserving either axis', () => {
    for (const invalid of [
      {},
      { ...point, latitude: null },
      { ...point, latitude: NaN },
      { ...point, longitude: Infinity },
      { ...point, latitude: -90.01 },
      { ...point, longitude: 180.01 },
      { latitude: 0, longitude: 0 },
    ]) {
      expect(hasCoordinates(invalid)).toBe(false);
    }
    expect(hasCoordinates({ longitude: -180, latitude: 0 })).toBe(true);
    expect(hasCoordinates({ longitude: 0, latitude: 90 })).toBe(true);
  });

  test('uses a chosen label and verified county before falling back to existing location fields', () => {
    const fallback = ['旧镇', '西省', '中国'];
    expect(placeLabel('家', east, fallback)).toEqual({ title: '家', subtitle: '东省 · 山城市 · 青石县' });
    expect(placeLabel(undefined, east, fallback)).toEqual({ title: '青石县', subtitle: '东省 · 山城市' });
    expect(placeLabel(undefined, undefined, fallback)).toEqual({ title: '旧镇', subtitle: '西省 · 中国' });
    expect(placeLabel(undefined, undefined, ['', '中国', '中国'])).toEqual({ title: '中国', subtitle: '' });
    expect(placeLabel(undefined, undefined, [])).toEqual({ title: '', subtitle: '' });
    expect(combine('直辖市', '直辖市', '', null, '新区')).toBe('直辖市 · 新区');
  });
});

describe('personal places and offline search', () => {
  test('validates stored names, coordinate ranges and whole-metre radii', () => {
    expect(readPersonal(null)).toEqual([]);
    expect(() => readPersonal('{}')).toThrow(TypeError);
    const records = [
      home,
      null,
      { ...home, name: '  ' },
      { ...home, name: 'x'.repeat(65) },
      { ...home, longitude: -181 },
      ...[9, 50.5, 5001].map((radius) => ({ ...home, radius })),
    ];
    expect(readPersonal(JSON.stringify(records))).toEqual([home]);
  });

  test('only chooses the closest personal place within its own radius', () => {
    const other = { ...home, name: '工作室', latitude: 30.5002 };
    expect(personalMatch(point, [other, home])).toEqual(home);
    expect(personalMatch(point, [other])).toEqual(other);
    expect(personalMatch(point, [{ ...other, radius: 10 }])).toBeUndefined();
    expect(personalMatch(point, [])).toBeUndefined();
  });

  test('ranks aliases before prefixes, preserves distinct counties and retains exact search radii', () => {
    const park = { ...point, name: '青石公园', aliases: ['青石', 'Qīng Shí'], radius: 65 };
    const hall = { ...point, name: '青石会馆' };
    const search = searchable([east, west], [hall, park], [home]);
    expect(search('  · ', 5)).toEqual([]);
    expect(search('青', 5)).toEqual([]);
    expect(search('家', 5).map((p) => searchCircle(p))).toEqual([[point.latitude, point.longitude, 50]]);
    expect(search('青石', 1).map((p) => p.title)).toEqual(['青石公园']);
    expect(search('QING, shi', 5).map((p) => searchCircle(p))).toEqual([[point.latitude, point.longitude, 65]]);
    expect(search('会馆', 5).map((p) => searchCircle(p))).toEqual([[point.latitude, point.longitude, 120]]);
    expect(search('青石县', 5).map((p) => p.subtitle)).toEqual(['东省 · 山城市', '西省 · 河城市']);
    expect(search('西省 · 河城市', 5).map((p) => searchCircle(p))).toEqual([[30.8, 100.2, 5000]]);
  });
});
