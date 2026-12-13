import type { CityBoundaries } from '#lib/utils/city-coverage.ts';
import type { County, Landmark } from '#lib/utils/offline-places.ts';

// 只从本站读取公开的静态文件。路径只含省份编码，不把经纬度发给地名服务。
async function data<T>(path: string): Promise<T> {
  const response = await fetch('/map-data/' + path + '.json', { credentials: 'omit', mode: 'same-origin' });
  if (!response.ok) throw new Error('Place catalog unavailable');
  return response.json();
}

export const getCounties = () => data<County[]>('china-counties/index');
export const getLandmarks = (osm: boolean) => data<Landmark[]>(osm ? 'china-pois-osm' : 'china-pois');
export const getBoundaries = (code: string) => {
  if (!/^\d{2}$/.test(code)) throw new Error('Invalid province');
  return data<CityBoundaries>('china-counties/' + code);
};
