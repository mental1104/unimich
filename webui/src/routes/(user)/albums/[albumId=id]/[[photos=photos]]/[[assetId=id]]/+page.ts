import { getAlbumInfoQuery } from '#lib/queries/album.query.ts';
import { queryClient } from '#lib/queries/client.ts';
import { authenticate } from '#lib/utils/auth.ts';
import { loadBrowsePreferences } from '#lib/utils/browse-preferences.ts';
import type { PageLoad } from './$types';

export const load = (async ({ params, url }) => {
  await authenticate(url);

  const [album] = await Promise.all([
    queryClient.query({ ...getAlbumInfoQuery(params.albumId), staleTime: 0 }),
    loadBrowsePreferences(`album:${params.albumId}`),
  ]);

  return {
    meta: {
      title: album.albumName,
    },
  };
}) satisfies PageLoad;
