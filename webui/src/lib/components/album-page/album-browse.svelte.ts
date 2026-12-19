import { browsePreferences } from '#lib/utils/browse-preferences.ts';
import { ratingOptions } from '#lib/utils/browse-ratings.ts';
import { photoOrder } from '#lib/utils/photo-order.svelte.ts';
import type { SearchPresetConditions } from '#lib/utils/search-presets.ts';
import { AssetOrder, AssetTypeEnum } from '@immich/sdk';

// 相簿内照片共用布局偏好，独立于每个相簿的筛选、排序和封面设置。
export function albumPhotoLayout() {
  const preferences = browsePreferences('albums');
  let square = $state(preferences.read('square') === 'true');
  return {
    get square() {
      return square;
    },
    toggle() {
      square = !square;
      preferences.save('square', String(square));
    },
  };
}

export function albumBrowse(id: string, conditions?: SearchPresetConditions, fallback = AssetOrder.Desc) {
  const preferences = browsePreferences(`album:${id}`);
  const sorting = photoOrder(preferences, fallback);
  const media = preferences.read('media');
  let type = $state(media === AssetTypeEnum.Image || media === AssetTypeEnum.Video ? media : undefined);
  let favorites = $state(preferences.read('albumFilter') === 'favorite');
  // 截图常被评为低星。首次查看时保留全部星级，之后尊重该相簿的个人选择。
  const allRatings =
    conditions?.rating !== undefined ||
    conditions?.directory?.path.startsWith('/**/') ||
    Boolean(conditions?.pixelSizes?.length) ||
    conditions?.mediaCategory === 'lightroom-result' ||
    conditions?.versionCount !== undefined ||
    conditions?.mediaCategory === 'versions-over-three' ||
    conditions?.mediaCategory === 'affinity-result' ||
    conditions?.mediaCategory === 'iphone-screenshot' ||
    conditions?.mediaCategory === 'ipad-screenshot';
  let ratings = $state(allRatings && !preferences.read('ratings') ? [] : preferences.ratings());
  const query = $derived({
    media: type,
    favorites,
    ratings:
      ratings.length > 0 && ratings.length < ratingOptions.length
        ? ratings.map((value) => value ?? 0).join(',')
        : undefined,
  });
  return {
    id,
    sorting,
    layout: albumPhotoLayout(),
    get query() {
      return query;
    },
    get ratings() {
      return ratings;
    },
    setRatings(next: (number | null)[]) {
      ratings = preferences.saveRatings(next);
    },
    setMedia(next: AssetTypeEnum | undefined) {
      type = next;
      preferences.save('media', next ?? 'all');
    },
    toggleFavorites() {
      favorites = !favorites;
      preferences.save('albumFilter', favorites ? 'favorite' : 'all');
    },
  };
}
