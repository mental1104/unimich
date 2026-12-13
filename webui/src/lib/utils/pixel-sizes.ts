import type { SearchPresetConditions } from '#lib/utils/search-presets.ts';
import type { MessageFormatter } from 'svelte-i18n';

export const tallPortrait = 'tall-portrait';
export const maxPixelSizes = 32;
export const screenshotSizes = {
  'iphone-screenshot': [
    '1125x2436',
    '1179x2556',
    '1242x2208',
    '1170x2532',
    '1242x2688',
    '1284x2778',
    '1290x2796',
    '1206x2622',
    '1320x2868',
    '828x1792',
    '750x1334',
  ],
  'ipad-screenshot': [
    '768x1024',
    '1668x2224',
    '1668x2388',
    '1536x2048',
    '1620x2160',
    '1640x2360',
    '1488x2266',
    '2048x2732',
    '1668x2420',
    '2064x2752',
  ],
};

export function screenshotPreset(key: keyof typeof screenshotSizes) {
  const sizes = screenshotSizes[key].map((pair) => pair + ':rotate');
  if (key === 'iphone-screenshot') sizes.push(tallPortrait);
  return sizes;
}

// 旧规则继续可读。只在编辑草稿中展开，不在打开相簿时写回。
export function editableSizes(conditions: SearchPresetConditions): SearchPresetConditions {
  const { mediaCategory, ...rest } = conditions;
  if (!conditions.pixelSizes && (mediaCategory === 'iphone-screenshot' || mediaCategory === 'ipad-screenshot')) {
    return { ...rest, pixelSizes: screenshotPreset(mediaCategory) };
  }
  return conditions;
}

export function pixelSizeLabel(sizes: string[], t: MessageFormatter) {
  return sizes
    .map((size) => (size === tallPortrait ? t('pixel_tall') : size.replace(':rotate', ' ↔').replace('x', ' × ')))
    .join(' / ');
}
