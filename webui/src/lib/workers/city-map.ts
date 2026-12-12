import { buildCityMap } from '#lib/utils/city-map.ts';

// 只请求本站的静态边界。坐标从浏览器内存传入，不发送给地图服务。
async function load(coordinates: Float64Array) {
  const response = await fetch('/map-data/china-cities.json');
  if (!response.ok) throw new Error('Unable to load city boundaries');
  const result = buildCityMap(await response.json(), coordinates);
  postMessage(result, { transfer: [result.membership.buffer] });
}

addEventListener('message', (event: MessageEvent<Float64Array>) => {
  void load(event.data).catch(() => postMessage(null));
});
