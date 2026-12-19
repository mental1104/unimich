import type { SearchPreset } from '#lib/queries/search-preset.query.ts';
import type { Rule } from '#lib/queries/tag-rules.query.ts';
import type { SearchPresetConditions } from '#lib/utils/search-presets.ts';
import type { TagResponseDto } from '@immich/sdk';

type Tag = Pick<TagResponseDto, 'id' | 'value'>;
type Album = Pick<SearchPreset, 'id' | 'name' | 'conditions'>;
type Enrichment = Pick<Rule, 'id' | 'name' | 'conditions' | 'tagId' | 'enabled'>;
type Kind = 'tag' | 'album' | 'rule';
export type DraftCheck = { kind: Kind; name: string; conditions?: SearchPresetConditions; tagId?: string; id?: string };
export type Finding = {
  group: string;
  title: string;
  reason: string;
  tag?: Tag;
  otherTag?: Tag;
  otherAlbum?: Album;
  album?: Album;
  media?: 'image' | 'video';
};

const synonyms = [
  ['猫', '猫咪', '猫猫'],
  ['狗', '狗狗', '犬'],
  ['餐饮', '美食', '吃饭'],
  ['自拍', '自拍照'],
  ['花卉', '花草'],
  ['证件照', '证件照片'],
  ['风光', '风景'],
  ['日落', '落日', '夕阳'],
  ['日出', '朝阳'],
  ['儿童', '孩子', '小孩'],
];
function normalize(value: string) {
  return value
    .normalize('NFKC')
    .toLowerCase()
    .replaceAll(/[\s_·-]+/gu, '');
}
function leaf(path: string) {
  return path.split('/').at(-1) ?? '';
}
function similarity(a: string, b: string) {
  if (!a || !b) return '';
  if (a === b) return '同名';
  if (synonyms.some((set) => set.includes(a) && set.includes(b))) return '近义';
  if (
    Math.min(a.length, b.length) >= 2 &&
    Math.min(a.length, b.length) / Math.max(a.length, b.length) >= 0.5 &&
    (a.includes(b) || b.includes(a))
  )
    return '名称相近';
  return '';
}

// 仅对无顺序语义的条件排序，保留 null、布尔值、范围以及分组边界。
function signature(value: unknown, key = ''): string {
  if (Array.isArray(value)) {
    const items = value.map((v) => signature(v));
    if (['tagIds', 'personIds', 'anyOf', 'deviceModels', 'pixelSizes', 'exifConditions'].includes(key)) items.sort();
    return '[' + items.join(',') + ']';
  }
  if (value && typeof value === 'object') {
    return (
      '{' +
      Object.entries(value)
        .filter(([, v]) => v !== undefined)
        .sort(([a], [b]) => (a < b ? -1 : a > b ? 1 : 0))
        .map(([k, v]) => JSON.stringify(k) + ':' + signature(v, k))
        .join(',') +
      '}'
    );
  }
  return JSON.stringify(value);
}

export function singleTag(conditions?: SearchPresetConditions) {
  if (conditions?.tagIds?.length !== 1) return;
  if (Object.entries(conditions).some(([key, v]) => v !== undefined && key !== 'tagIds' && key !== 'mediaType')) return;
  const media = conditions.mediaType;
  if (media !== undefined && media !== 'image' && media !== 'video') return;
  return { id: conditions.tagIds[0], media };
}
export function duplicateIndex(tags: Tag[], albums: Album[], rules: Enrichment[]) {
  const byId = new Map(tags.map((t) => [t.id, t]));
  const parents = new Set(tags.map((t) => t.value.slice(0, Math.max(0, t.value.lastIndexOf('/')))));
  const names = tags.map((tag) => ({ tag, key: normalize(leaf(tag.value)) }));
  const saved = albums.map((album) => ({ album, key: normalize(album.name), filter: signature(album.conditions) }));
  const registered = rules.map((rule) => ({ rule, key: normalize(rule.name), filter: signature(rule.conditions) }));

  function hints(d: DraftCheck) {
    const name = normalize(d.kind === 'tag' ? leaf(d.name) : d.name);
    const filter = d.conditions ? signature(d.conditions) : '{}';
    const exact: string[] = [],
      near: string[] = [];
    if (d.kind === 'album') {
      const simple = singleTag(d.conditions);
      const tag = simple && byId.get(simple.id);
      if (simple && tag)
        exact.push(
          simple.media
            ? '仅在标签「' +
                tag.value +
                '」上限定了' +
                (simple.media === 'image' ? '图片' : '视频') +
                '，可先用标签筛选。'
            : '只按「' + tag.value + '」分类，可直接查看该标签。',
        );
    }
    if (d.kind !== 'tag') {
      for (const { album, filter: f } of saved) {
        if (d.kind === 'album' && album.id === d.id) continue;
        if (filter !== '{}' && f === filter)
          exact.push(
            '与智能相簿「' +
              album.name +
              '」条件相同。' +
              (d.kind === 'rule' ? '富化仅匹配本人元数据已就绪的素材。' : '可复用现有相簿。'),
          );
      }
      for (const { rule, key, filter: f } of registered) {
        if (d.kind !== 'rule' || ((filter === '{}' || filter !== f) && (!name || name !== key))) {
          continue;
        }

        const reason =
          filter === f
            ? d.tagId === rule.tagId
              ? '目标和条件相同'
              : '匹配条件相同，目标为「' + (byId.get(rule.tagId)?.value ?? '未知标签') + '」'
            : '同名，请换一个名称';
        exact.unshift('「' + rule.name + '」' + (rule.enabled ? '' : '（已暂停）') + '与当前规则' + reason + '。');
      }
    }
    if (name) {
      for (const { tag, key } of names) {
        const why = similarity(name, key);
        if (!why || (d.kind === 'rule' && tag.id === d.tagId)) continue;
        const message = '与标签「' + tag.value + '」' + why + '，可考虑复用。';
        if (why === '同名') exact.unshift(message);
        else near.push(message);
      }
      for (const { album, key, filter: existing } of saved) {
        if (d.kind === 'album' && album.id === d.id) continue;
        const why = similarity(name, key);
        if (!why || (filter !== '{}' && existing === filter)) continue;
        const message = '与智能相簿「' + album.name + '」' + why + '，请确认用途。';
        if (why === '同名') exact.push(message);
        else near.push(message);
      }
    }
    return [...new Set([...exact, ...near])];
  }

  function findings() {
    const out: Finding[] = [];
    const leaves = names.filter((t) => !parents.has(t.tag.value));
    for (const [i, { tag, key }] of leaves.entries()) {
      for (let j = 0; j < i; j++) {
        const other = leaves[j],
          why = similarity(key, other.key);
        if (why)
          out.push({
            group: '标签相近',
            title: tag.value + ' · ' + other.tag.value,
            reason: why + '，请核对分类语境。',
            tag,
            otherTag: other.tag,
          });
      }
    }
    const filters = new Map<string, Album>();
    const albumNames = new Map<string, Album>();
    for (const { album, filter, key } of saved) {
      const simple = singleTag(album.conditions);
      const tag = simple && byId.get(simple.id);
      if (tag && simple) {
        const media = simple.media;
        out.push({
          group: media ? '仅限类型' : '仅用标签',
          title: album.name,
          tag,
          album,
          media,
          reason: media
            ? '仅多了' + (media === 'image' ? '图片' : '视频') + '限制，新增其他类型时结果可能不同。'
            : '仅按此标签分类，可直接从标签浏览。',
        });
      }
      const first = filters.get(filter) ?? albumNames.get(key);
      if (first)
        out.push({
          group: '相簿相近',
          title: album.name + ' · ' + first.name,
          album,
          otherAlbum: first,
          reason: filters.has(filter) ? '两个智能相簿的条件相同。' : '相簿同名，条件不同。',
        });
      if (filter !== '{}' && !filters.has(filter)) filters.set(filter, album);
      if (key && !albumNames.has(key)) albumNames.set(key, album);
      for (const item of leaves) {
        if (item.tag.id === tag?.id) continue;
        const why = similarity(key, item.key);
        if (why === '同名' || why === '近义')
          out.push({
            group: '跨类同名或近义',
            title: album.name,
            album,
            tag: item.tag,
            reason: why + '，相簿有其他条件，请区分主题和素材属性。',
          });
      }
    }
    const previous = new Map<string, Enrichment>();
    for (const { rule, filter } of registered) {
      const tag = byId.get(rule.tagId);
      const other = previous.get(filter),
        album = filters.get(filter);
      if (other || album)
        out.push({
          group: '富化规则',
          title: rule.name + (rule.enabled ? '' : '（已暂停）'),
          tag,
          album,
          reason: [
            other ? '与规则「' + other.name + '」条件相同。' : '',
            album ? '与智能相簿「' + album.name + '」条件相同。' : '',
            '执行范围可能不同。',
          ].join(''),
        });
      if (filter !== '{}') previous.set(filter, rule);
    }
    return out;
  }
  return { hints, findings };
}
