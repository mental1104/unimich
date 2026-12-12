import type { GeoJSONSource } from 'maplibre-gl';
import type { SelectionBBox } from './types.ts';

const pageSize = 5000;

// 只保留 ID 和范围，避免把整个大聚合点的 GeoJSON 一次传给主线程并留在内存中。
export async function readClusterSelection(
  source: Pick<GeoJSONSource, 'getClusterLeaves'>,
  clusterId: number,
  pointCount: number,
  isCurrent: () => boolean,
) {
  const ids: string[] = [];
  const bbox: SelectionBBox = { west: Infinity, south: Infinity, east: -Infinity, north: -Infinity };
  while (ids.length < pointCount) {
    const limit = Math.min(pageSize, pointCount - ids.length);
    const leaves = await source.getClusterLeaves(clusterId, limit, ids.length);
    if (!isCurrent()) {
      return;
    }
    if (leaves.length !== limit) {
      throw new Error('Incomplete map cluster selection');
    }
    for (const { geometry, properties } of leaves) {
      if (geometry.type !== 'Point' || typeof properties?.id !== 'string') {
        throw new Error('Invalid map cluster point');
      }
      const [longitude, latitude] = geometry.coordinates;
      ids.push(properties.id);
      bbox.west = Math.min(bbox.west, longitude);
      bbox.south = Math.min(bbox.south, latitude);
      bbox.east = Math.max(bbox.east, longitude);
      bbox.north = Math.max(bbox.north, latitude);
    }
  }
  return { ids, bbox };
}
