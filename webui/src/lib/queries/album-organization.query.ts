import { authManager } from '#lib/managers/auth-manager.svelte.ts';
import { queryClient } from '#lib/queries/client.ts';
import { searchCatalogQueryKey, searchPresetsQueryKey } from '#lib/queries/search-preset.query.ts';
import { getBaseUrl } from '@immich/sdk';

export type Organization = Record<string, string>;

function endpoint(user: string) {
  return getBaseUrl() + '/fork/browse-preferences/album-organization?userId=' + encodeURIComponent(user);
}

export function organizationQuery() {
  const user = authManager.user.id;
  return {
    queryKey: ['album-organization', user],
    gcTime: 0,
    retry: false,
    queryFn: async ({ signal }: { signal: AbortSignal }): Promise<Organization> => {
      const response = await fetch(endpoint(user), { credentials: 'include', signal });
      if (!response.ok) throw new Error('Cannot load album organization');
      return response.json();
    },
  };
}

export async function saveOrganization(user: string, patch: Organization) {
  const response = await fetch(endpoint(user), {
    method: 'PATCH',
    credentials: 'include',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(patch),
  });
  if (!response.ok) throw new Error('Cannot save album organization');
  await Promise.all(
    [['album-organization', user], searchCatalogQueryKey, searchPresetsQueryKey, ['pending-review']].map((queryKey) =>
      queryClient.invalidateQueries({ queryKey }),
    ),
  );
}
