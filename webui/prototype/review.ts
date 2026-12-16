import { labels, position, stats, type Photo, type Point } from './catalog.ts';

type LocalPhoto = Pick<Photo, 'w' | 'h' | 'focal' | 'av' | 'tv' | 'iso' | 'model' | 'lens' | 'date' | 'eye'> & {
  group: number;
  peak: Point;
  image: string;
};
function point(v: Point) {
  return Array.isArray(v) && v.length === 2 && v.every((n) => Number.isFinite(n) && n >= 0 && n <= 100);
}
export async function loadPack(file: File): Promise<Photo[]> {
  if (file.size > 80 * 1024 * 1024) throw new Error('文件过大');
  const data: LocalPhoto[] = JSON.parse(await file.text());
  if (!Array.isArray(data) || data.length < 2 || data.length > 80) throw new Error('需要同组照片');
  return data.map((p, i) => {
    if (
      !/^data:image\/jpeg;base64,[A-Za-z0-9+/]+=*$/u.test(p.image) ||
      !point(p.eye) ||
      !point(p.peak) ||
      [p.w, p.h, p.av, p.focal, p.iso].some((v) => !(Number.isFinite(v) && v > 0)) ||
      !Number.isSafeInteger(p.group) ||
      [p.tv, p.model, p.lens, p.date].some((v) => typeof v !== 'string') ||
      data.every((q) => q === p || q.group !== p.group)
    )
      throw new Error('样片格式不正确');
    return {
      w: p.w,
      h: p.h,
      av: p.av,
      tv: p.tv,
      iso: p.iso,
      model: p.model,
      lens: p.lens,
      date: p.date,
      focal: p.focal,
      eq: null,
      image: p.image,
      source: '本机预览',
      key: 'local' + p.group,
      id: 'local-' + i,
      c: [0, 0, 100, 100],
      subject: p.peak,
      eye: p.eye,
      body: null,
      shot: '风光',
      relation: '—',
      geom: ['主峰与边缘', '', p.peak, null, []],
      land: [0],
      scenes: [],
      cover: -1,
      hot: [0, 0, 0, 0],
      light: [0, 0, 0, 0],
      path: '',
    };
  });
}
export function differences(photos: Photo[], landscape: boolean) {
  const rows = labels.map((name, i) => ({ name, values: photos.map((p) => stats(p)[i]) }));
  const pct = (n: number) => n.toFixed(1) + '%';
  if (landscape && photos.length > 0) {
    const first = photos[0].geom;
    if (first?.[2])
      rows.unshift({
        name: '主峰位置 X / Y',
        values: photos.map((p) =>
          p.geom?.[2]
            ? position(p, p.geom[2])
                .map((v) => pct(v))
                .join(' / ')
            : '—',
        ),
      });
    if (photos[0].image)
      rows.splice(
        rows.findIndex((r) => r.name === '主体位置 X / Y'),
        1,
      );
    if (first?.[0] === '地平线' || first?.[3]) {
      const axis = first[3];
      rows.unshift({
        name: axis ? '倒影轴高度' : '地平线距顶',
        values: photos.map((p) => pct(position(p, [0, axis ?? 45])[1])),
      });
    }
    if (first?.[4].length)
      rows.unshift({
        name: '天空 / 陆地 / 水面',
        values: photos.map((p) => p.geom?.[4].map((v) => pct(v)).join(' / ') ?? '—'),
      });
  }
  return rows
    .filter((r) => r.values.some((v) => v !== '—'))
    .map((r) => ({ ...r, changed: new Set(r.values).size > 1 }))
    .sort((a, b) => Number(b.changed) - Number(a.changed));
}
export function observation(p: Photo, kind: number, group: number, fallback: string) {
  const [x, y] = position(p, p.subject);
  const [u, v] = position(p, p.eye);
  if (kind === 2) {
    const side =
      Math.abs(u - x) < 4
        ? '几乎没有左右偏移'
        : '比主体偏' + (u > x ? '右' : '左') + Math.round(Math.abs(x - u)) + '% 画宽';
    return (
      '视觉重心' +
      side +
      '，' +
      (Math.abs(y - v) < 4 ? '高度接近' : (v < y ? '偏上' : '偏下') + Math.round(Math.abs(y - v)) + '% 画高') +
      '。' +
      fallback
    );
  }
  if (kind === 1) return p.relation + '。' + fallback;
  if (kind === 3 && group === 1)
    return '海平线在距顶 ' + position(p, [0, 45])[1].toFixed(1) + '% 处。试着比较上下留白。';
  if (kind === 3 && group === 0 && p.geom?.[2])
    return '峰顶上方还留了 ' + position(p, p.geom[2])[1].toFixed(1) + '% 画高。' + fallback;
  if (kind === 0 && group === 7) return '人物纵向占幅 ' + stats(p)[5] + '，脚下留白 ' + stats(p)[8] + '。' + fallback;
  return fallback;
}
