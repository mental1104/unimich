import type { GeoPhoto } from '#lib/queries/geo-fill.query.ts';
import { expect, test } from 'vitest';
import {
  captureClock,
  dayGroups,
  matchReferences,
  photoGroup,
  references,
  selectionRange,
  updateSelection,
} from './geo-fill.ts';

const moment = Date.parse('2026-01-01T00:00:00+08:00');
function sample(offset: number, extras: Partial<GeoPhoto> = {}): GeoPhoto {
  const instant = moment + offset * 60_000;
  return {
    id: String(offset),
    camera: 'Test',
    fileName: 'a.jpg',
    takenAt: new Date(instant).toISOString(),
    localDateTime: new Date(instant + 8 * 3_600_000).toISOString().slice(0, 19),
    latitude: 31,
    longitude: 121,
    ...extras,
  };
}

test('uses camera calendar days across New Year and only adjusts the matching clock', () => {
  const input = sample(2),
    adjusted = captureClock(input, -3);
  expect(adjusted.local).toBe('2025-12-31T23:59');
  expect(adjusted.range).toEqual({ from: '2025-12-29T16:00:00.000Z', until: '2026-01-01T16:00:00.000Z' });
  expect(input).toEqual(sample(2));
  expect(captureClock(input, 0).range.from).toBe('2025-12-30T16:00:00.000Z');
});

test('date headers select just their own section, even after crossing time zones', () => {
  const photos = [sample(10), sample(1), sample(-1), sample(-2, { localDateTime: sample(10).localDateTime })];
  expect([...dayGroups(photos)]).toEqual([
    [0, ['10', '1']],
    [2, ['-1']],
    [3, ['-2']],
  ]);
});

test('supports nonadjacent and backwards range selection without adding the photo in focus', () => {
  const photos = [sample(10), sample(2), sample(-1, { camera: 'Other' }), sample(-50)];
  const first = updateSelection(new Set(['2']), selectionRange(photos, '-50'), true)!;
  expect([...first]).toEqual(['2', '-50']);
  const range = selectionRange(photos, '2', '-50');
  expect(range).toEqual(['2', '-1', '-50']);
  expect([...updateSelection(first, range, true)!]).toEqual(['2', '-50', '-1']);
  expect([...updateSelection(first, range, false)!]).toEqual([]);
  expect(selectionRange(photos, '2', 'gone')).toEqual(['2']);
  expect(selectionRange(photos, 'gone', '2')).toEqual([]);
});

test('applies overlapping selections up to 200 and rejects overflow without changing the batch', () => {
  const ids = Array.from({ length: 200 }, (_, i) => String(i));
  const full = updateSelection(new Set(['1']), ids, true)!;
  expect(full.size).toBe(200);
  expect(updateSelection(full, ['2', '201'], true)).toBeUndefined();
  expect(updateSelection(full, ['2'], false)?.size).toBe(199);
  expect(full.has('201')).toBe(false);
  expect(full.has('2')).toBe(true);
});

test('chooses an actual photo across the antimeridian and excludes filled and invalid locations', () => {
  const sorted = references([
    sample(5, { longitude: -179.9998 }),
    sample(0, { batch: 'batch' }),
    sample(-1, { latitude: 91 }),
    sample(-2, { longitude: 179.9998 }),
    sample(1, { embedded: true }),
  ]);
  const result = matchReferences(sorted, moment);
  expect(sorted.map((p) => p.id)).toEqual(['-2', '5']);
  expect(result.suggestion?.longitude).toBe(179.9998);
  expect(result.distance).toBeLessThan(50);
});

test('excludes the GPS placeholder but keeps points on either axis', () => {
  expect(
    references([
      sample(-1, { latitude: 0 }),
      sample(0, { latitude: 0, longitude: 0 }),
      sample(1, { longitude: 0 }),
    ]).map((p) => p.id),
  ).toEqual(['-1', '1']);
});

test('does not invent a location across a river, a time gap or with one side missing', () => {
  for (const list of [
    [sample(-1), sample(2, { longitude: 121.01 })],
    [sample(-31), sample(1)],
    [sample(-3)],
    [sample(3)],
    [],
  ]) {
    expect(matchReferences(references(list), moment).suggestion).toBeUndefined();
  }
});

test('breaks groups at camera, calendar, gap and user boundaries and bounds a large burst', () => {
  const list = [sample(22), sample(8), sample(5), sample(1), sample(-1), sample(-2, { camera: 'Other' })];
  expect(photoGroup(list, 2, new Set()).map((p) => p.id)).toEqual(['8', '5', '1']);
  expect(photoGroup(list, 2, new Set(['5'])).map((p) => p.id)).toEqual(['5', '1']);
  expect(photoGroup(list, 4, new Set())).toHaveLength(1);
  expect(photoGroup([sample(2, { camera: '' }), sample(1, { camera: '' })], 0, new Set())).toHaveLength(1);
  expect(
    photoGroup(
      Array.from({ length: 300 }, (_, i) => sample(i / 10)),
      99,
      new Set(),
    ),
  ).toHaveLength(200);
});
