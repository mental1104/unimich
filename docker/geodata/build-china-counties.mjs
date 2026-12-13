// 在临时目录离线转换已校验的 CTAmap GeoPackage。重建步骤见 china-counties.LICENSE.txt。
import { execFileSync } from 'node:child_process';
import { createHash } from 'node:crypto';
import { mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { DatabaseSync } from 'node:sqlite';
import polylabel from 'polylabel';
import wkx from 'wkx';

const source = 'T2026_county.gpkg';
const checksum = '4c7f4cfed6ff0bf96ed569ef3a653bc19506c4e95781349b201084349a19c980';
if (createHash('sha256').update(readFileSync(source)).digest('hex') !== checksum) {
  throw new Error('Unexpected CTAmap source');
}

// 与现有城市图层使用相同的范围。省级记录和无区划代码的要素不充当县级区划。
function extract() {
  const db = new DatabaseSync(source, { readOnly: true });
  const rows = db.prepare(`SELECT code, 地名 AS name, 地级 AS city, 省级 AS province, 省级类 AS kind, geom
    FROM T2026_county WHERE code NOT IN ('0','710000') ORDER BY code`);
  const features = [];
  for (const { code, name, city, province, kind, geom } of rows.iterate()) {
    const buffer = Buffer.from(geom);
    // 本版 GeoPackage 使用小端 WGS84 和 XY 包络，WKB 自第 40 字节开始。
    if (buffer[3] !== 3 || buffer.readInt32LE(4) !== 4326) throw new Error('Unexpected geometry header ' + code);
    const geometry = wkx.Geometry.parse(buffer.subarray(40)).toGeoJSON();
    const parent = city !== '不统计' ? city : kind === '直辖市' || kind === '特别行政区' ? province : '';
    features.push({
      type: 'Feature',
      properties: { code, name, city: parent, province },
      geometry,
    });
  }
  db.close();
  return { type: 'FeatureCollection', features };
}

function simplify() {
  const temp = mkdtempSync('county-');
  try {
    writeFileSync(temp + '/raw.json', JSON.stringify(extract()));
    // 先按全国拓扑统一简化，再分省，防止相邻省份独立简化时产生不同的共享边线。
    // 面积较小的区和莽山湘粤省界周围的四个县级单元保留更多细节。
    execFileSync(
      resolve('node_modules/.bin/mapshaper'),
      [
        'raw.json',
        '-clean',
        'gap-width=0',
        '-simplify',
        'variable',
        'interval=this.area < 400000000 || ["431022","440232","440281","441823"].includes(code) ? "40m" : "110m"',
        'keep-shapes',
        'dp',
        '-clean',
        'gap-width=0',
        '-o',
        'format=geojson',
        'precision=0.0001',
        'rfc7946',
        'simple.json',
      ],
      { cwd: temp, stdio: 'inherit' },
    );
    return JSON.parse(readFileSync(temp + '/simple.json', 'utf8')).features;
  } finally {
    rmSync(temp, { recursive: true });
  }
}

function outerArea([ring]) {
  return Math.abs(ring.slice(1).reduce((area, [x, y], i) => area + x * ring[i][1] - y * ring[i][0], 0));
}

const index = [];
const provinces = new Map();
for (const { geometry, properties } of simplify()) {
  const parts = geometry.type === 'Polygon' ? [geometry.coordinates] : geometry.coordinates;
  let west = 180,
    south = 90,
    east = -180,
    north = -90;
  let best = parts[0];
  for (const polygon of parts) {
    if (outerArea(polygon) > outerArea(best)) best = polygon;
    for (const ring of polygon) {
      if (ring.length < 4 || ring[0].join() !== ring.at(-1).join()) throw new Error('Invalid ring ' + properties.code);
      for (const [x, y] of ring) {
        west = Math.min(west, x);
        south = Math.min(south, y);
        east = Math.max(east, x);
        north = Math.max(north, y);
      }
    }
  }
  const bbox = [west, south, east, north];
  // 取最大面的内部标注点，避免几何质心落到辖区外。
  properties.center = polylabel(best, 0.0001).map((n) => Number(n.toFixed(5)));
  const prefix = properties.code.slice(0, 2);
  if (!provinces.has(prefix)) provinces.set(prefix, []);
  provinces.get(prefix).push({ type: 'Feature', properties, geometry });
  index.push({ ...properties, bbox });
}

if (index.length !== 2852 || provinces.size !== 33 || new Set(index.map((row) => row.code)).size !== index.length) {
  throw new Error('Unexpected county coverage');
}
mkdirSync('china-counties');
function list(rows) {
  return '[\n' + rows.map((item) => JSON.stringify(item)).join(',\n') + '\n]';
}
writeFileSync('china-counties/index.json', list(index) + '\n');
for (const [prefix, features] of provinces) {
  writeFileSync(
    'china-counties/' + prefix + '.json',
    '{"type":"FeatureCollection","features":' + list(features) + '}\n',
  );
}
