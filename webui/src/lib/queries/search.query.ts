import { isPanoramaImage } from '#lib/components/asset-viewer/x5/x5-jpg.ts';
import { registerPanoramaLayoutIds } from '#lib/managers/panorama-layout.svelte.ts';
import { defaultRatings, encodeRatings } from '#lib/utils/browse-ratings.ts';
import { AssetTypeEnum, AssetVisibility, searchAssets, searchRandom } from '@immich/sdk';
import { infiniteQueryOptions, queryOptions } from '@tanstack/svelte-query';

export const searchQueryKey = ['search'] as const;

/**
@param userId 当前登录账号，仅用于隔离查询缓存；服务端仍按正常鉴权限定资产范围。
@returns 通过投影标记或已验证X5规格识别的照片ID集合，最多读取10页并缓存5分钟。
可见的2:1候选共用此查询，不逐张获取详情；分享链接不调用此私人图库查询。
*/
export const getX5PanoramaIdsQuery = (userId: string) =>
  queryOptions({
    queryKey: [...searchQueryKey, 'x5-panorama-thumbnails', userId],
    staleTime: 5 * 60_000,
    gcTime: 5 * 60_000,
    queryFn: async ({ signal }) => {
      const ids: string[] = [];
      for (let page = 1; page <= 10; page++) {
        const result = await searchAssets(
          {
            metadataSearchDto: {
              type: AssetTypeEnum.Image,
              make: 'Arashi Vision',
              model: 'Insta360 X5',
              withExif: true,
              withDeleted: false,
              size: 1000,
              page,
            },
          },
          { signal },
        );
        ids.push(...result.assets.items.filter(isPanoramaImage).map((asset) => asset.id));
        if (!result.assets.nextPage) break;
      }
      registerPanoramaLayoutIds(userId, ids);
      return ids;
    },
  });

export const randomPageSize = 60;
type RandomPosition = { seed: number; after: string };
/** 每轮首屏产生新种子，后续根据最后一项继续。 */

export const getRandomPhotosQuery = (
  selection: (number | null)[],
  filter?: { type?: AssetTypeEnum; favorites?: boolean },
) => {
  const encoded = encodeRatings(selection);
  const ratings = encoded === encodeRatings(defaultRatings) ? undefined : encoded;
  return infiniteQueryOptions({
    initialPageParam: undefined as RandomPosition | undefined,
    queryKey: [
      ...searchQueryKey,
      'random-photos',
      ratings,
      filter ? filter.type : AssetTypeEnum.Image,
      Boolean(filter?.favorites),
    ],
    // 查看器打开、关闭和重新聚焦时保留当前批次，避免用户浏览途中照片被替换。
    staleTime: Infinity,
    // 显式限定可见范围；请求失败由共享查询错误处理显示，取消信号传给 SDK。
    queryFn: async ({ signal, pageParam }) => {
      const seed = pageParam?.seed ?? crypto.getRandomValues(new Uint32Array(1))[0];
      const { timelineExclusions } = await import('./collection.query.ts');
      const forkExclusions = await timelineExclusions(signal, !filter?.favorites);
      const extra = { forkShuffle: { seed, after: pageParam?.after }, ...(forkExclusions && { forkExclusions }) };
      const items = await searchRandom(
        {
          ratings,
          randomSearchDto: {
            ...extra,
            type: filter ? filter.type : AssetTypeEnum.Image,
            isFavorite: filter?.favorites || undefined,
            visibility: AssetVisibility.Timeline,
            size: randomPageSize,
            withDeleted: false,
          },
        },
        { signal },
      );
      const after = items.at(-1)?.id;
      return {
        items,
        seed,
        next: items.length === randomPageSize && after && after !== pageParam?.after ? { seed, after } : undefined,
      };
    },
    getNextPageParam: (last) => last.next,
  });
};
