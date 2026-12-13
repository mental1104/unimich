// 由 WDQS 的公开 XML 快照离线生成。依赖只安装在临时目录，步骤见 china-pois.LICENSE.txt。
import { readFileSync, writeFileSync } from 'node:fs';
import { join, resolve } from 'node:path';
import { pathToFileURL } from 'node:url';
import * as OpenCC from 'opencc-js';

const [repo, ...files] = process.argv.slice(2);
if (!repo || !files.length) throw new Error('Expected checkout and WDQS XML file(s)');
const root = resolve(repo, 'webui/static/map-data');
const { boundaryLookup } = await import(pathToFileURL(resolve(repo, 'webui/src/lib/utils/city-coverage.ts')));
const areas = JSON.parse(readFileSync(join(root, 'china-cities.json')));
const cityAt = boundaryLookup(areas);
const simplify = OpenCC.Converter({ from: 'tw', to: 'cn' });

// 半径是建议展示为“附近”的距离，不代表场馆或景区的边界。
const types = [
  [
    /(?:景区|风景名胜区|国家森林公园|国家地质公园|国家公园|自然保护区|度假区|九寨沟|鼓浪屿|都江堰|八达岭|三峡|长隆欢乐世界|欢乐谷|环球影城|世界之窗|磁器口古镇|河下古镇)$/u,
    '景区',
    320,
  ],
  [/(?:公园|动植物园|动物园|植物园|游乐园|乐园|园博园|颐和园|圆明园|拙政园|豫园|狮子林|留园|个园|何园)$/u, '公园', 170],
  [
    /(?:博物馆|博物院|博物园|纪念馆|美术馆|图书馆|科技馆|展览馆|艺术馆|文化馆|海洋馆|水族馆|音乐厅|剧院|大剧场)$/u,
    '文化场馆',
    95,
  ],
  [
    /(?:天安门|中山陵|秦始皇陵|兵马俑|寺|寺院|道观|庙|教堂|座堂|书院|大佛|石窟|宫|故居|纪念堂|纪念碑|祠|陵园|王府|皇陵|牌坊|天坛|钟楼|鼓楼|古城|城墙|遗址)$/u,
    '古迹与人文',
    95,
  ],
  [/(?:国际机场|民用机场|航空站|航站楼)$/u, '机场', 400],
  [/(?:站|铁路车站|客运码头|轮渡码头)$/u, '车站码头', 65],
  [/(?:体育馆|体育场|体育中心|运动场|足球场|游泳馆|滑雪场|会展中心)$/u, '场馆', 155],
  [
    /(?:大桥|大厦|中心大楼|酒店|宾馆|饭店|饭店大楼|电视塔|塔|宝塔|广场|地标|步行街|老街|历史街区|外滩|长城|摩天轮|风雨桥|东方明珠广播电视塔|黄鹤楼|岳阳楼|滕王阁)$/u,
    '地标',
    90,
  ],
  [/(?:大学|学院|大学校区)$/u, '校园', 145],
  [/(?:山|峰|湖|洱海|瀑布|峡谷|溶洞|沙滩|海滩|天池|温泉|冰川|海水浴场)$/u, '自然景观', 180],
];
const excluded =
  /(?:解放军|武装警察|部队|发电站|电站|水文站|气象站|电视台|变电站|加油站|收费站|雷达站|换流站|通信站|边检站|电视站|废物站|转运站|观测站|航天|火箭|基地|军事|军用|核电|试验|实习|战役|事故|事件|遗留|已拆除|原址|旧址|旧站|规划中|已废弃|废站)/u;
const catalog = new Map();
const ambiguous = new Set();
for (const file of files) {
  const xml = readFileSync(file, 'utf8');
  if (!xml.trimEnd().endsWith('</sparql>')) throw new Error('Incomplete WDQS response');
  for (const [, row] of xml.matchAll(/<result>([\s\S]*?)<\/result>/gu)) {
    const source = row.match(/\/entity\/(Q\d+)<\/uri>/u)?.[1];
    const point = row.match(/Point\(([-.\d]+) ([-.\d]+)\)/u);
    const label = row.match(/<literal xml:lang=['"]zh['"]>([^<&]+)<\/literal>/u)?.[1];
    if (!point || !source || !label || ambiguous.has(source)) continue;
    const original = label.replace(/\s*\([^)]*\)$/u, '').trim();
    if (!/\p{Script=Han}/u.test(original) || original.length < 2 || original.length > 35) continue;
    const name = simplify(original);
    if (excluded.test(name)) continue;
    const type = types.find(([r]) => r.test(name));
    if (!type) continue;
    const longitude = Number(Number(point[1]).toFixed(6));
    const latitude = Number(Number(point[2]).toFixed(6));
    if (!(longitude >= 73 && longitude <= 136 && latitude >= 16 && latitude <= 54)) continue;
    const city = areas.features[cityAt(longitude, latitude)]?.properties.name;
    if (!city) continue;
    const previous = catalog.get(source);
    if (previous && (longitude !== previous.longitude || latitude !== previous.latitude)) {
      catalog.delete(source);
      ambiguous.add(source);
      continue;
    }
    const aliases = original === name ? undefined : [original];
    catalog.set(source, {
      name,
      latitude,
      longitude,
      city,
      category: type[1],
      radius: type[2],
      aliases,
      source,
    });
  }
}
const places = [...catalog.values()].sort((a, b) => Number(a.source.slice(1)) - Number(b.source.slice(1)));
if (places.length < 1000) throw new Error('Unexpectedly small POI snapshot');
writeFileSync(join(root, 'china-pois.json'), '[\n' + places.map((p) => JSON.stringify(p)).join(',\n') + '\n]\n');
console.log('Places', places.length, 'Cities', new Set(places.map((p) => p.city)).size);
