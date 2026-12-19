import { MediaType } from '#lib/constants.ts';
import type { SearchFilter } from '#lib/types.ts';
import { deviceLabel } from '#lib/utils/capture-devices.ts';
import type { SearchConditionAtom, SearchPresetConditions } from '#lib/utils/search-presets.ts';
import {
  mdiAccount,
  mdiArchiveOutline,
  mdiAspectRatio,
  mdiCalendarBlank,
  mdiCamera,
  mdiCellphone,
  mdiFolderImage,
  mdiHeartOutline,
  mdiImage,
  mdiImageSizeSelectLarge,
  mdiMapMarker,
  mdiPanorama,
  mdiStarOutline,
  mdiTagMultiple,
  mdiTune,
} from '@mdi/js';
import type { Component } from 'svelte';
import type { MessageFormatter } from 'svelte-i18n';
import SearchCameraSection from './SearchCameraSection.svelte';
import SearchDateSection from './SearchDateSection.svelte';
import SearchDeviceSection from './SearchDeviceSection.svelte';
import SearchDirectorySection from './SearchDirectorySection.svelte';
import SearchFileNameSection from './SearchFileNameSection.svelte';
import SearchLocationSection from './SearchLocationSection.svelte';
import SearchMediaCategorySection from './SearchMediaCategorySection.svelte';
import SearchPeopleFilter from './SearchPeopleFilter.svelte';
import SearchPortraitSection from './SearchPortraitSection.svelte';
import SearchResolutionSection from './SearchResolutionSection.svelte';
import SearchTagsFilter from './SearchTagsFilter.svelte';

export type SearchFilterGroup = 'content' | 'time-place' | 'capture' | 'organization';
export interface SearchChoice {
  id: string;
  label: string;
  selected: (filter: SearchFilter) => boolean;
  toggle: (filter: SearchFilter) => void;
}
export interface SearchFilterDefinition {
  id: string;
  title: string;
  description: string;
  group: SearchFilterGroup;
  icon: string;
  fields: Array<keyof SearchPresetConditions>;
  common?: boolean;
  combination?: 'search-mode';
  editor:
    | { kind: 'choices'; choices: SearchChoice[] }
    | { kind: 'custom'; component: Component }
    | { kind: 'versionCount' }
    | { kind: 'pixelSizes' }
    | { kind: 'exif' };
}

export function isSmartAlbumFilter(item: SearchFilterDefinition) {
  return ['media', 'rating', 'favorites'].includes(item.id);
}

/** 条件的可发现信息与编辑器集中定义；新增常规选项无需改面板的分组、计数或渲染分支。 */
export function getSearchFilterDefinitions(
  t: MessageFormatter,
  features: { tags: boolean; ratings: boolean },
): SearchFilterDefinition[] {
  const media = (id: MediaType.Image | MediaType.Video): SearchChoice => ({
    id,
    label: t(id === MediaType.Image ? 'image' : 'video'),
    selected: (filter) => filter.mediaType === id,
    toggle: (filter) => {
      filter.mediaType = filter.mediaType === id ? MediaType.All : id;
    },
  });
  const booleanChoice = (field: 'isFavorite' | 'isArchive' | 'isPanorama', label: string): SearchChoice => ({
    id: field,
    label,
    selected: (filter) => (field === 'isPanorama' ? Boolean(filter.isPanorama) : filter.display[field]),
    toggle: (filter) => {
      if (field === 'isPanorama') filter.isPanorama = !filter.isPanorama;
      else filter.display[field] = !filter.display[field];
    },
  });
  return [
    {
      id: 'fileName',
      title: t('search_file_name'),
      description: t('search_file_hint'),
      group: 'organization',
      icon: mdiImage,
      fields: ['fileName'],
      editor: { kind: 'custom', component: SearchFileNameSection },
    },
    {
      id: 'directory',
      title: t('search_directory'),
      description: t('search_directory_hint'),
      group: 'organization',
      icon: mdiFolderImage,
      fields: ['directory'],
      editor: { kind: 'custom', component: SearchDirectorySection },
    },
    {
      id: 'media',
      title: t('media'),
      description: t('media_type_description'),
      group: 'content',
      icon: mdiImage,
      fields: ['mediaType'],
      editor: { kind: 'choices', choices: [media(MediaType.Image), media(MediaType.Video)] },
    },
    {
      id: 'people',
      combination: 'search-mode' as const,
      title: t('people'),
      description: t('people_search_description'),
      group: 'content',
      icon: mdiAccount,
      fields: ['personIds'],
      common: true,
      editor: { kind: 'custom', component: SearchPeopleFilter },
    },
    {
      id: 'date',
      title: t('date'),
      description: t('search_filter_date_description'),
      group: 'time-place',
      icon: mdiCalendarBlank,
      fields: ['takenAfter', 'takenBefore'],
      common: true,
      editor: { kind: 'custom', component: SearchDateSection },
    },
    {
      id: 'places',
      title: t('places'),
      description: t('search_filter_location_description'),
      group: 'time-place',
      icon: mdiMapMarker,
      fields: ['country', 'state', 'city', 'geo'],
      common: true,
      editor: { kind: 'custom', component: SearchLocationSection },
    },
    {
      id: 'device',
      title: t('capture_device'),
      description: t('capture_device_description'),
      group: 'capture',
      icon: mdiCellphone,
      fields: ['deviceModels'],
      editor: { kind: 'custom', component: SearchDeviceSection },
    },
    {
      id: 'camera',
      title: t('camera_lens'),
      description: t('camera_lens_description'),
      group: 'capture',
      icon: mdiCamera,
      fields: ['make', 'model', 'lensModel'],
      editor: { kind: 'custom', component: SearchCameraSection },
    },
    {
      id: 'exif',
      title: t('search_panel_exposure'),
      description: t('search_panel_exposure_hint'),
      group: 'capture',
      icon: mdiTune,
      fields: ['exifConditions'],
      editor: { kind: 'exif' },
    },
    {
      id: 'pixelSizes',
      title: t('pixel_size'),
      description: t('pixel_size_hint'),
      group: 'content',
      icon: mdiImageSizeSelectLarge,
      fields: ['pixelSizes'],
      editor: { kind: 'pixelSizes' },
    },
    {
      id: 'versionCount',
      title: t('photo_versions_gt'),
      description: t('photo_versions_gt_hint'),
      group: 'content',
      icon: mdiImage,
      fields: ['versionCount'],
      editor: { kind: 'versionCount' },
    },
    {
      id: 'mediaCategory',
      title: t('media_categories'),
      description: [t('screenshots'), t('lightroom_results'), t('affinity_results')].join(' · '),
      group: 'content',
      icon: mdiImage,
      fields: ['mediaCategory'],
      editor: { kind: 'custom', component: SearchMediaCategorySection },
    },
    {
      id: 'resolution',
      title: t('resolution'),
      description: t('resolution_filter_description'),
      group: 'content',
      icon: mdiAspectRatio,
      fields: ['resolution'],
      editor: { kind: 'custom', component: SearchResolutionSection },
    },
    {
      id: 'portrait',
      title: t('photoStudy.portrait'),
      description: t('photoStudy.searchHint'),
      group: 'content',
      icon: mdiImageSizeSelectLarge,
      fields: ['forkPlacement', 'forkShot'],
      editor: { kind: 'custom', component: SearchPortraitSection },
    },
    {
      id: 'orientation',
      title: t('orientation'),
      description: t('search_panel_orientation_hint'),
      group: 'content',
      icon: mdiImageSizeSelectLarge,
      fields: ['orientation'],
      editor: {
        kind: 'choices',
        choices: (['landscape', 'portrait'] as const).map((value) => ({
          id: value,
          label: t(value),
          selected: (filter) => filter.orientation === value,
          toggle: (filter) => {
            filter.orientation = filter.orientation === value ? undefined : value;
          },
        })),
      },
    },
    {
      id: 'panorama',
      title: t('panorama'),
      description: t('search_panel_panorama_hint'),
      group: 'content',
      icon: mdiPanorama,
      fields: ['isPanorama'],
      editor: { kind: 'choices', choices: [booleanChoice('isPanorama', t('panorama'))] },
    },
    {
      id: 'favorites',
      title: t('favorites'),
      description: t('search_panel_favorite_hint'),
      group: 'organization',
      icon: mdiHeartOutline,
      fields: ['isFavorite'],
      editor: { kind: 'choices', choices: [booleanChoice('isFavorite', t('favorites'))] },
    },
    {
      id: 'archive',
      title: t('archive'),
      description: t('search_panel_archive_hint'),
      group: 'organization',
      icon: mdiArchiveOutline,
      fields: ['isArchive'],
      editor: { kind: 'choices', choices: [booleanChoice('isArchive', t('archive'))] },
    },
    {
      id: 'albums',
      title: t('albums'),
      description: t('search_panel_album_hint'),
      group: 'organization',
      icon: mdiFolderImage,
      fields: ['albumStatus'],
      editor: {
        kind: 'choices',
        choices: (['in', 'notIn'] as const).map((value) => ({
          id: value,
          label: t(
            value === 'in' ? 'search_filter_display_option_in_album' : 'search_filter_display_option_not_in_album',
          ),
          selected: (filter) => filter.display.albumStatus === value,
          toggle: (filter) => {
            filter.display.albumStatus = filter.display.albumStatus === value ? 'all' : value;
          },
        })),
      },
    },
    ...(features.tags
      ? [
          {
            id: 'tags',
            combination: 'search-mode' as const,
            title: t('tags'),
            description: t('search_filter_tags_description'),
            group: 'organization' as const,
            icon: mdiTagMultiple,
            fields: ['tagIds' as const],
            editor: { kind: 'custom' as const, component: SearchTagsFilter },
          },
        ]
      : []),
    ...(features.ratings
      ? [
          {
            id: 'rating',
            title: t('rating'),
            description: t('search_panel_rating_hint'),
            group: 'organization' as const,
            icon: mdiStarOutline,
            fields: ['rating' as const],
            editor: {
              kind: 'choices' as const,
              choices: [5, 4, 3, 2, 1].map((value) => ({
                id: String(value),
                label: '★'.repeat(value),
                selected: (filter: SearchFilter) => filter.rating === value,
                toggle: (filter: SearchFilter) => {
                  filter.rating = filter.rating === value ? undefined : value;
                },
              })),
            },
          },
        ]
      : []),
  ];
}

export function matchesSearchFilter(definition: SearchFilterDefinition, query: string) {
  const words = query.trim().toLocaleLowerCase().split(/\s+/);
  const text = `${definition.title} ${definition.description}`.toLocaleLowerCase();
  return words.every((word) => text.includes(word));
}

export function countSearchFilter(definition: SearchFilterDefinition, atoms: SearchConditionAtom[]) {
  return atoms.filter((atom) =>
    definition.fields.some((field) => (field === 'exifConditions' ? atom.id.startsWith('exif:') : atom.id === field)),
  ).length;
}

/** 仅改界面摘要，不改变持久化条件或搜索请求；枚举、单位与设备别名以用户可读形式展示。 */
export function describeSearchAtom(atom: SearchConditionAtom, t: MessageFormatter) {
  const value = atom.conditions;
  if (value.orientation) return `${t('orientation')} · ${t(value.orientation)}`;
  if (value.albumStatus)
    return t(
      value.albumStatus === 'in'
        ? 'search_filter_display_option_in_album'
        : 'search_filter_display_option_not_in_album',
    );
  if (value.deviceModels)
    return `${t('capture_device')} · ${[...new Set(value.deviceModels.map((model) => deviceLabel(model)))].join(' / ')}`;
  if (value.tagIds === null) return t('untagged');
  if (value.country === '' || value.state === '' || value.city === '')
    return atom.label.replace(/ · $/, '') + ` · ${t('unknown')}`;
  if (value.exifConditions) {
    const condition = value.exifConditions[0];
    const unit = { iso: '', fNumber: '', exposureTime: ' s', focalLength: ' mm' }[condition.field];
    return atom.label + unit;
  }
  return atom.label;
}

/** 关系字段沿用实际请求形状：统一文字不改变平铺元数据的 all，曝光结构化与参考图保持 any。 */
export function searchRelationshipMode(filter: SearchFilter, clipEnabled: boolean): 'any' | 'all' {
  return Boolean(filter.fileName) ||
    Boolean(filter.directory) ||
    filter.versionCount !== undefined ||
    Boolean(filter.pixelSizes?.length) ||
    filter.exifConditions.length > 0 ||
    (clipEnabled && Boolean(filter.queryAssetId))
    ? 'any'
    : 'all';
}
