import { authManager } from '#lib/managers/auth-manager.svelte.ts';
import { querySceneStacks } from '#lib/queries/scene-stack.query.ts';
import { AssetTypeEnum, getTimeBucket, getTimeBuckets } from '@immich/sdk';
import { queryOptions } from '@tanstack/svelte-query';

export function studioPhotos(owner: string, albumId: string) {
  return queryOptions({
    queryKey: ['studio', owner, albumId],
    enabled: !!albumId,
    gcTime: 0,
    retry: false,
    refetchOnWindowFocus: false,
    queryFn: async ({ signal }) => {
      const params = { ...authManager.params, albumId, assetType: AssetTypeEnum.Image, withStacked: false };
      const months = await getTimeBuckets(params, { signal });
      const ids: string[] = [];
      for (const { timeBucket } of months) {
        const bucket = await getTimeBucket({ ...params, timeBucket }, { signal });
        ids.push(...bucket.id.filter((_, i) => bucket.isImage[i]));
      }
      return [...new Set(ids)];
    },
  });
}
export function studioGroups(owner: string, albumId: string, ids: string[], enabled: boolean) {
  return queryOptions({
    queryKey: ['studio-groups', owner, albumId, ids],
    enabled: enabled && ids.length > 1,
    gcTime: 0,
    retry: false,
    refetchOnWindowFocus: false,
    queryFn: ({ signal }) => querySceneStacks(ids, signal, true),
  });
}
