import { browsePreferences } from '#lib/utils/browse-preferences.ts';
import { ratingOptions } from '#lib/utils/browse-ratings.ts';
import { AssetTypeEnum } from '@immich/sdk';

export function albumBrowse(id: string, fixedRating?: number | null) {
  const preferences = browsePreferences(`album:${id}`);
  const media = preferences.read('media');
  let type = $state(media === AssetTypeEnum.Image || media === AssetTypeEnum.Video ? media : undefined);
  let favorites = $state(preferences.read('albumFilter') === 'favorite');
  // 已固定星级的规则初次打开时，不能被默认的 3–5 星过滤掉。
  let ratings = $state(fixedRating === undefined || preferences.read('ratings') ? preferences.ratings() : []);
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
