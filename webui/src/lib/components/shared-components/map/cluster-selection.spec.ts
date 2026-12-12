import type { Feature, Point } from 'geojson';
import { expect, test, vi } from 'vitest';
import { readClusterSelection } from './cluster-selection.ts';

function point(index: number): Feature<Point> {
  return {
    type: 'Feature',
    geometry: { type: 'Point', coordinates: [110 + index / 100_000, 25 - index / 100_000] },
    properties: { id: String(index) },
  };
}

test('selects the complete cluster in bounded pages and includes its final point in the bounds', async () => {
  const count = 25_661;
  const getClusterLeaves = vi.fn((clusterId: number, limit: number, offset: number) => {
    expect(clusterId).toBe(39);
    expect(limit).toBeLessThanOrEqual(5000);
    return Promise.resolve(
      Array.from({ length: Math.min(limit, count - offset) }, (_, index) => point(offset + index)),
    );
  });
  const selection = await readClusterSelection({ getClusterLeaves }, 39, count, () => true);
  expect(selection?.ids).toEqual(Array.from({ length: count }, (_, index) => String(index)));
  expect(selection?.bbox).toEqual({ west: 110, south: 24.7434, east: 110.2566, north: 25 });
  expect(getClusterLeaves).toHaveBeenLastCalledWith(39, 661, 25_000);
});

test('stops after a new selection supersedes the pending cluster', async () => {
  const getClusterLeaves = vi.fn().mockResolvedValue([point(0)]);
  const selection = await readClusterSelection({ getClusterLeaves }, 12, 15_000, () => false);
  expect(selection).toBeUndefined();
  expect(getClusterLeaves).toHaveBeenCalledTimes(1);
});

test('never presents an incomplete selection as all photos in a cluster', async () => {
  const getClusterLeaves = vi.fn().mockResolvedValue([point(0)]);
  await expect(readClusterSelection({ getClusterLeaves }, 12, 2, () => true)).rejects.toThrow('Incomplete');
});
