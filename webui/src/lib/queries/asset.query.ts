import { getAssetInfo } from '@immich/sdk';
import { queryOptions } from '@tanstack/svelte-query';

// 版本条只返回摘要。查看当前版本时补取其对焦信息，翻片后不保留旧文件详情。
export const getStackPhotoDetails = (userId: string, id: string, checksum: string) =>
  queryOptions({
    queryKey: ['stack-photo-details', userId, id, checksum],
    queryFn: ({ signal }) => getAssetInfo({ id }, { signal }),
    retry: false,
    gcTime: 0,
  });
