import type { FeatureCollection, MultiPolygon, Polygon, Position } from 'geojson';

export type CityBoundaries = FeatureCollection<Polygon | MultiPolygon, { name: string; code: string }>;

interface Part {
  city: number;
  west: number;
  east: number;
  south: number;
  north: number;
  bands: Map<number, number[]>;
}

const band = (lat: number) => Math.floor(lat * 64);
const cell = (lon: number, lat: number) => Math.floor(lat) * 361 + Math.floor(lon);

// 先用一度网格筛选多边形，再按纬度分带，只检查当前水平射线可能碰到的边。
function indexPart(grid: Map<number, Part[]>, city: number, rings: Position[][]) {
  const bands = new Map<number, number[]>();
  let west = Infinity;
  let east = -Infinity;
  let south = Infinity;
  let north = -Infinity;

  for (const ring of rings) {
    if (ring.length < 4) continue;
    for (let i = 1; i < ring.length; i++) {
      const [x1, y1] = ring[i - 1];
      const [x2, y2] = ring[i];
      if (!(Math.abs(x1) <= 180 && Math.abs(y1) <= 90 && Math.abs(x2) <= 180 && Math.abs(y2) <= 90)) {
        throw new RangeError('Invalid city boundary coordinate');
      }
      west = Math.min(west, x1);
      east = Math.max(east, x1);
      south = Math.min(south, y1);
      north = Math.max(north, y1);
      const last = band(Math.max(y1, y2));
      for (let row = band(Math.min(y1, y2)); row <= last; row++) {
        const edges = bands.get(row);
        if (edges) edges.push(x1, y1, x2, y2);
        else bands.set(row, [x1, y1, x2, y2]);
      }
    }
  }

  const part = { city, west, east, south, north, bands };
  for (let lat = Math.floor(south); lat <= north; lat++) {
    for (let lon = Math.floor(west); lon <= east; lon++) {
      const key = cell(lon, lat);
      const candidates = grid.get(key);
      if (candidates) candidates.push(part);
      else grid.set(key, [part]);
    }
  }
}

function contains(part: Part, x: number, y: number) {
  if (x < part.west || x > part.east || y < part.south || y > part.north) return false;
  const edges = part.bands.get(band(y));
  if (!edges) return false;

  // 外环和内洞统一按奇偶规则判断。射线经过顶点时只计一侧，落在边界上则直接命中。
  let inside = false;
  for (let i = 0; i < edges.length; i += 4) {
    const x1 = edges[i];
    const y1 = edges[i + 1];
    const x2 = edges[i + 2];
    const y2 = edges[i + 3];
    if (y < Math.min(y1, y2) || y > Math.max(y1, y2)) continue;
    const dx = x2 - x1;
    const dy = y2 - y1;
    const cross = dx * (y - y1) - dy * (x - x1);
    if (Math.abs(cross) <= 1e-12 * (Math.abs(dx) + Math.abs(dy)) && x >= Math.min(x1, x2) && x <= Math.max(x1, x2)) {
      return true;
    }
    const crosses = y1 <= y ? y2 > y : y2 <= y;
    const onRight = dy > 0 ? cross > 0 : cross < 0;
    if (crosses && onRight) inside = !inside;
  }
  return inside;
}

// 足迹地图与按省加载的区县共用同一个包含判定，按需复用索引。
export function boundaryLookup(boundaries: CityBoundaries) {
  const grid = new Map<number, Part[]>();
  for (const [city, { geometry }] of boundaries.features.entries()) {
    const parts = geometry.type === 'Polygon' ? [geometry.coordinates] : geometry.coordinates;
    for (const rings of parts) indexPart(grid, city, rings);
  }

  return (lon: number, lat: number) => grid.get(cell(lon, lat))?.find((part) => contains(part, lon, lat))?.city ?? -1;
}

/** 每对经度、纬度对应一个城市要素下标。未覆盖返回 -1，共界点只归入文件中靠前的城市。 */
export function assignCities(boundaries: CityBoundaries, coordinates: Float64Array): Int32Array {
  if (coordinates.length % 2 !== 0) throw new RangeError('Expected longitude/latitude pairs');
  const result = new Int32Array(coordinates.length / 2).fill(-1);
  if (result.length === 0) return result;

  const lookup = boundaryLookup(boundaries);
  for (let i = 0; i < result.length; i++) result[i] = lookup(coordinates[i * 2], coordinates[i * 2 + 1]);
  return result;
}
