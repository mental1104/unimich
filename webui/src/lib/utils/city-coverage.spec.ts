import type { MultiPolygon, Polygon } from 'geojson';
import { describe, expect, test } from 'vitest';
import { assignCities, type CityBoundaries } from './city-coverage.ts';

const boundaries = (...geometries: (Polygon | MultiPolygon)[]): CityBoundaries => ({
  type: 'FeatureCollection',
  features: geometries.map((geometry, index) => ({
    type: 'Feature',
    properties: { code: String(index), name: 'City ' + index },
    geometry,
  })),
});

const square = (x: number, y: number, size: number) => [
  [x, y],
  [x + size, y],
  [x + size, y + size],
  [x, y + size],
  [x, y],
];

describe('assignCities', () => {
  test('keeps marker order, treats a shared edge and vertex as one city, and excludes uncovered points', () => {
    const cities = boundaries(
      { type: 'Polygon', coordinates: [square(113, 22, 1)] },
      { type: 'Polygon', coordinates: [square(114, 22, 1)] },
    );
    const pairs = new Float64Array([114.1, 22.5, 114, 22.5, 114, 23, 113.9, 22.5, 115, 23, 115.001, 23, 22.5, 114]);
    expect([...assignCities(cities, pairs)]).toEqual([1, 0, 0, 0, 1, -1, -1]);
  });

  test('supports disjoint parts, inner holes, enclaves and opposite ring orientations', () => {
    const cities = boundaries(
      { type: 'MultiPolygon', coordinates: [[square(-2, -2, 2), square(-1.5, -1.5, 1)], [square(3, 5, 1).reverse()]] },
      { type: 'Polygon', coordinates: [square(-1.4, -1.4, 0.3)] },
    );
    const pairs = new Float64Array([-1.9, -1, -1, -1, -1.5, -1, -1.2, -1.2, 3.9, 5.1, 1, 2]);
    expect([...assignCities(cities, pairs)]).toEqual([0, -1, 0, 1, 0, -1]);
  });

  test('checks concave boundaries, sloped segments and horizontal rays through vertices', () => {
    const cities = boundaries({
      type: 'Polygon',
      coordinates: [
        [
          [0, 0],
          [2, 0],
          [2, 2],
          [1, 1],
          [0, 2],
          [0, 0],
        ],
      ],
    });
    const pairs = new Float64Array([1, 1.5, 1, 1, 0.1, 1, 1.2, 1.2, 1.2, 1.201, 0.1, 0, 0, 2]);
    expect([...assignCities(cities, pairs)]).toEqual([-1, 0, 0, 0, -1, 0, 0]);
  });

  test('handles empty data, invalid coordinates and incomplete pairs', () => {
    const cities = boundaries({ type: 'Polygon', coordinates: [square(0, 0, 1)] });
    expect(assignCities(cities, new Float64Array())).toHaveLength(0);
    expect([...assignCities(boundaries(), new Float64Array([0, 0]))]).toEqual([-1]);
    expect([...assignCities(cities, new Float64Array([NaN, 0.5, 1, Infinity]))]).toEqual([-1, -1]);
    expect(() => assignCities(cities, new Float64Array([1]))).toThrow(RangeError);
  });
});
