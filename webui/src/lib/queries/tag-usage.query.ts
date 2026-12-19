import { getBaseUrl } from '@immich/sdk';
import { queryOptions } from '@tanstack/svelte-query';

export interface TagUsage {
  dagNode?: 'semantic';
  id: string;
  source: string;
  count: number;
  concept?: string;
}

export const tagUsageKey = ['fork-tag-usage'];
export const getTagUsageQuery = () =>
  queryOptions({
    queryKey: tagUsageKey,
    gcTime: 0,
    retry: false,
    queryFn: async ({ signal }): Promise<TagUsage[]> => {
      const response = await fetch(getBaseUrl() + '/fork/tags/usage', { credentials: 'include', signal });
      if (!response.ok) throw new Error('Tag usage unavailable');
      return response.json();
    },
  });
