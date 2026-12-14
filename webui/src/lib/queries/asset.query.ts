import { getAssetInfo } from '@immich/sdk';
import { queryOptions } from '@tanstack/svelte-query';

// 版本条返回摘要，仅在用户查看详情时补取当前文件。查询随面板失效，避免在不同访问上下文复用。
export const getStackPhotoDetails = (userId: string, id: string, checksum: string) =>
  queryOptions({
    queryKey: ['stack-photo-details', userId, id, checksum],
    queryFn: ({ signal }) => getAssetInfo({ id }, { signal }),
    retry: false,
    gcTime: 0,
  });
