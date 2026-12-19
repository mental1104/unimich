import { MediaType, QueryType } from '#lib/constants.ts';
import type { SearchExifCondition, SearchFilter } from '#lib/types.ts';
import type { DirectoryRule, FileNameRule } from '#lib/utils/file-search-rules.ts';
import { mediaCategories, selectableMediaCategories, type MediaCategory } from '#lib/utils/media-categories.ts';
import { pixelSizeLabel } from '#lib/utils/pixel-sizes.ts';
import type { MediaResolution } from '@immich/sdk';
import type { MessageFormatter } from 'svelte-i18n';
import { SvelteSet } from 'svelte/reactivity';
import { captureBoundary, circleLabel, readDates, type Circle } from './travel-filter.ts';

/** 可持久化的原子条件；空值表示“无标签/无评分”，缺省表示不覆盖此项。 */
export interface SearchPresetConditions {
  anyOf?: SearchPresetConditions[];
  query?: { value: string; type: SearchFilter['queryType'] };
  queryAssetId?: string;
  personIds?: string[];
  tagIds?: string[] | null;
  country?: string;
  state?: string;
  city?: string;
  make?: string;
  model?: string;
  lensModel?: string;
  deviceModels?: string[];
  takenAfter?: string;
  takenBefore?: string;
  isArchive?: true;
  isFavorite?: true;
  albumStatus?: 'in' | 'notIn';
  mediaType?: MediaType.Image | MediaType.Video;
  isPanorama?: true;
  versionCount?: number;
  mediaCategory?: MediaCategory;
  geo?: Circle;
  forkShot?: string[];
  forkPlacement?: string[];
  pixelSizes?: string[];
  resolution?: MediaResolution;
  orientation?: SearchFilter['orientation'];
  rating?: number | null;
  exifConditions?: SearchExifCondition[];
  fileName?: FileNameRule;
  directory?: DirectoryRule;
}

/** 登记项里的一个可单独勾选或移除的条件，id按字段和运算符稳定识别。 */
export interface SearchConditionAtom {
  id: string;
  label: string;
  conditions: SearchPresetConditions;
}

/** @param filter 当前实际生效条件，不修改。@returns 没有Set/DateTime的独立快照；未选条件保持缺省。 */
export function portraitLabels(key: 'forkShot' | 'forkPlacement', values: string[], t: MessageFormatter) {
  return values
    .map((v) => {
      if (key === 'forkPlacement' && /^(grid|heat)\d+$/.test(v)) {
        const n = v.startsWith('grid') ? 3 : 10,
          i = Number(v.slice(4));
        return (
          t(n === 3 ? 'photoStudy.grid' : 'photoStudy.heat') +
          ' · ' +
          t('photoStudy.coverCell', { values: { x: (i % n) + 1, y: Math.floor(i / n) + 1 } })
        );
      }
      return (
        (v.startsWith('cross') ? t('photoStudy.gold') + ' · ' : '') +
        t(((key === 'forkShot' ? 'gear.shot_' : 'photoStudy.layout_') + v) as import('svelte-i18n').Translations)
      );
    })
    .join(' · ');
}
export function captureSearchConditions(filter: SearchFilter): SearchPresetConditions {
  return {
    query: filter.query.trim() ? { value: filter.query.trim(), type: QueryType.SMART } : undefined,
    queryAssetId: filter.queryAssetId,
    fileName: filter.fileName ? { ...filter.fileName, values: [...filter.fileName.values] } : undefined,
    directory: filter.directory ? { ...filter.directory } : undefined,
    personIds: filter.personIds.size > 0 ? [...filter.personIds] : undefined,
    tagIds: filter.tagIds === null ? null : filter.tagIds.size > 0 ? [...filter.tagIds] : undefined,
    ...filter.location,
    ...filter.camera,
    deviceModels: filter.deviceModels?.length ? [...filter.deviceModels] : undefined,
    takenAfter: captureBoundary(filter.date.takenAfter, filter.date.afterTime),
    takenBefore: captureBoundary(filter.date.takenBefore, filter.date.beforeTime),
    isArchive: filter.display.isArchive ? true : undefined,
    isFavorite: filter.display.isFavorite ? true : undefined,
    albumStatus: filter.display.albumStatus === 'all' ? undefined : filter.display.albumStatus,
    mediaType: filter.mediaType === MediaType.All ? undefined : filter.mediaType,
    isPanorama: filter.isPanorama ? true : undefined,
    versionCount: filter.versionCount,
    mediaCategory: filter.mediaCategory,
    anyOf: filter.anyOf,
    geo: filter.geo ? [...filter.geo] : undefined,
    forkShot: filter.forkShot?.length ? [...filter.forkShot] : undefined,
    forkPlacement: filter.forkPlacement?.length ? [...filter.forkPlacement] : undefined,
    pixelSizes: filter.pixelSizes?.length ? [...filter.pixelSizes] : undefined,
    resolution: filter.resolution,
    orientation: filter.orientation,
    rating: filter.rating,
    exifConditions:
      filter.exifConditions.length > 0 ? filter.exifConditions.map((condition) => ({ ...condition })) : undefined,
  };
}

/** @param conditions 登记项或当前快照。@param t 当前界面翻译。@returns 可逐项勾选的条件，数值范围上下界分别列出。 */
export function getSearchConditionAtoms(
  conditions: SearchPresetConditions,
  t: MessageFormatter,
): SearchConditionAtom[] {
  if (conditions.mediaCategory === 'versions-over-three') {
    conditions = { ...conditions, mediaCategory: undefined, versionCount: conditions.versionCount ?? 3 };
  }
  const labels: Record<Exclude<keyof SearchPresetConditions, 'exifConditions'>, string> = {
    fileName: t('search_file_name'),
    directory: t('search_directory'),
    query: t('search'),
    queryAssetId: t('search'),
    personIds: t('people'),
    tagIds: t('tags'),
    country: t('country'),
    state: t('state'),
    city: t('city'),
    make: t('camera'),
    model: t('camera'),
    lensModel: t('camera_lens'),
    deviceModels: t('capture_device'),
    takenAfter: `${t('date')} ≥`,
    takenBefore: `${t('date')} ≤`,
    isArchive: t('archive'),
    isFavorite: t('favorites'),
    albumStatus: t('albums'),
    mediaType: t('media'),
    isPanorama: t('panorama'),
    versionCount: t('photo_versions_gt'),
    mediaCategory: t('media_categories'),
    anyOf: t('rule_groups'),
    geo: t('geo_circle'),
    forkShot: t('photoStudy.shot'),
    forkPlacement: t('photography_research.fields.placement'),
    pixelSizes: t('pixel_size'),
    resolution: t('resolution'),
    orientation: t('orientation'),
    rating: t('rating'),
  };
  const atoms: SearchConditionAtom[] = [];
  for (const key of Object.keys(labels) as Array<keyof typeof labels>) {
    const value = conditions[key];
    if (value === undefined) continue;
    let detail: string;
    switch (key) {
      case 'fileName': {
        const rule = conditions.fileName!;
        detail = `${t(({ contains: 'search_file_contains', startsWith: 'search_file_starts', endsWith: 'search_file_ends' } as const)[rule.operator])} ${rule.values.join(' / ')}`;
        break;
      }
      case 'directory': {
        const rule = conditions.directory!;
        detail = `${rule.path} · ${t(rule.recursive ? 'search_directory_recursive' : 'search_directory_direct')}`;
        break;
      }
      case 'query': {
        detail = conditions.query!.value;
        break;
      }
      case 'anyOf': {
        detail = conditions
          .anyOf!.map(
            (group) =>
              '(' +
              getSearchConditionAtoms(group, t)
                .map((a) => a.label)
                .join(' ∧ ') +
              ')',
          )
          .join(' ∨ ');
        break;
      }
      case 'geo': {
        detail = circleLabel(conditions.geo!);
        break;
      }
      case 'forkShot':
      case 'forkPlacement': {
        detail = portraitLabels(key, conditions[key]!, t);
        break;
      }
      case 'pixelSizes': {
        detail = pixelSizeLabel(conditions.pixelSizes!, t);
        break;
      }
      case 'mediaCategory': {
        detail = t(mediaCategories.find((item) => item.id === value)!.title);
        break;
      }
      case 'mediaType': {
        detail = t(value === MediaType.Image ? 'photos' : 'videos');
        break;
      }
      default: {
        if (Array.isArray(value)) detail = key === 'deviceModels' ? value.join(', ') : String(value.length);
        else detail = value === true ? '' : value === null ? t('none') : String(value);
      }
    }
    atoms.push({ id: key, label: `${labels[key]}${detail ? ` · ${detail}` : ''}`, conditions: { [key]: value } });
  }
  for (const condition of conditions.exifConditions ?? []) {
    const { field, operator, value } = condition;
    atoms.push({
      id: `exif:${field}:${operator}`,
      label: `${t(({ iso: 'iso', fNumber: 'f_number', exposureTime: 'exposure_time', focalLength: 'focal_length' } as const)[field])} ${{ gt: '>', gte: '≥', lt: '<', lte: '≤', eq: '=' }[operator]} ${value}`,
      conditions: { exifConditions: [{ ...condition }] },
    });
  }
  return atoms;
}

/** @param target 当前编辑状态，会按所含字段修改。@param conditions 已校验登记项。@returns 无；仅替换指定字段，其余条件及不同EXIF运算符保留。 */
export function applySearchConditions(target: SearchFilter, conditions: SearchPresetConditions): void {
  if (conditions.fileName) target.fileName = { ...conditions.fileName, values: [...conditions.fileName.values] };
  if (conditions.directory) target.directory = { ...conditions.directory };
  if (conditions.query) {
    target.query = conditions.query.value;
    target.queryType = conditions.query.type;
  }
  if (conditions.queryAssetId !== undefined) target.queryAssetId = conditions.queryAssetId;
  if (conditions.personIds) target.personIds = new SvelteSet(conditions.personIds);
  if (conditions.tagIds !== undefined)
    target.tagIds = conditions.tagIds === null ? null : new SvelteSet(conditions.tagIds);
  for (const key of ['country', 'state', 'city'] as const)
    if (conditions[key] !== undefined) target.location[key] = conditions[key];
  for (const key of ['make', 'model', 'lensModel'] as const)
    if (conditions[key] !== undefined) target.camera[key] = conditions[key];
  if (conditions.deviceModels) target.deviceModels = [...conditions.deviceModels];
  if (conditions.anyOf) target.anyOf = conditions.anyOf;
  if (conditions.geo) target.geo = [...conditions.geo];
  const dates = readDates(conditions.takenAfter, conditions.takenBefore);
  if (conditions.takenAfter) {
    target.date.takenAfter = dates.takenAfter;
    target.date.afterTime = dates.afterTime;
  }
  if (conditions.takenBefore) {
    target.date.takenBefore = dates.takenBefore;
    target.date.beforeTime = dates.beforeTime;
  }
  if (conditions.isArchive !== undefined) target.display.isArchive = conditions.isArchive;
  if (conditions.isFavorite !== undefined) target.display.isFavorite = conditions.isFavorite;
  if (conditions.albumStatus !== undefined) target.display.albumStatus = conditions.albumStatus;
  if (conditions.mediaType !== undefined) target.mediaType = conditions.mediaType;
  if (conditions.isPanorama !== undefined) target.isPanorama = conditions.isPanorama;
  if (conditions.mediaCategory === 'versions-over-three') target.versionCount = 3;
  else if (conditions.mediaCategory !== undefined) target.mediaCategory = conditions.mediaCategory;
  if (conditions.versionCount !== undefined) target.versionCount = conditions.versionCount;
  if (conditions.forkShot) target.forkShot = [...conditions.forkShot];
  if (conditions.forkPlacement) target.forkPlacement = [...conditions.forkPlacement];
  if (conditions.pixelSizes) target.pixelSizes = [...conditions.pixelSizes];
  if (conditions.resolution !== undefined) target.resolution = conditions.resolution;
  if (conditions.orientation !== undefined) target.orientation = conditions.orientation;
  if (conditions.rating !== undefined) target.rating = conditions.rating;
  for (const condition of conditions.exifConditions ?? []) {
    target.exifConditions = [
      ...target.exifConditions.filter(
        (existing) => existing.field !== condition.field || existing.operator !== condition.operator,
      ),
      { ...condition },
    ];
  }
}

/** @param atoms 被勾选的原子条件。@returns 可写入登记表的组合，保留多个EXIF上下界。 */
export function combineSearchConditions(atoms: readonly SearchConditionAtom[]): SearchPresetConditions {
  const combined: SearchPresetConditions = {};
  for (const { conditions } of atoms) {
    const previous = combined.exifConditions ?? [];
    Object.assign(combined, conditions);
    if (conditions.exifConditions) combined.exifConditions = [...previous, ...conditions.exifConditions];
  }
  return combined;
}

/** 内置项沿用既有来源识别规则，集中在登记弹框展示，不再占用原子筛选菜单。 */
export const builtInSearchPresets = selectableMediaCategories.map((category) => ({
  id: `builtin:${category.id}`,
  title: category.title,
  description: category.description,
  conditions: {
    mediaCategory: category.id,
    mediaType: category.type === 'VIDEO' ? MediaType.Video : MediaType.Image,
  } satisfies SearchPresetConditions,
}));
