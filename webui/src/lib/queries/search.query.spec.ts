import { queryClient } from '#lib/queries/client.ts';
import { getX5PanoramaIdsQuery } from '#lib/queries/search.query.ts';
import { factory } from '#test/unit/factories.ts';
import { test } from '#test/unit/fixtures.ts';
import { expect } from 'vitest';

/** 多张可见候选共用一份相机目录，普通2:1图、双鱼眼原片和其他投影不会误入。 */
test('shares a bounded X5 catalog query and isolates account caches', async ({ api, data }) => {
  const photos = [11_904, 5888].map((width) =>
    factory.asset({
      originalFileName: 'export.jpg',
      exifInfo: { make: 'Arashi Vision', model: 'Insta360 X5', exifImageWidth: width, exifImageHeight: width / 2 },
    }),
  );
  const rejected = factory.asset({ originalFileName: 'source.insp', exifInfo: photos[0].exifInfo });
  let requests = 0;
  api.on({
    searchAssets: () => {
      requests++;
      return {
        json: {
          assets: { count: 3, total: 3, items: [...photos, rejected], facets: [], nextPage: null, nextCursor: null },
          albums: { count: 0, total: 0, items: [], facets: [] },
        },
      };
    },
  });
  const options = getX5PanoramaIdsQuery(data.user.id);
  const [first, second] = await Promise.all([queryClient.query(options), queryClient.query(options)]);
  expect(first).toEqual(photos.map((photo) => photo.id));
  expect(second).toEqual(first);
  expect(requests).toBe(1);
  expect(getX5PanoramaIdsQuery('another-user').queryKey).not.toEqual(options.queryKey);
  expect(api.searchAssets).toHaveBeenCalledWith({
    body: expect.objectContaining({ make: 'Arashi Vision', model: 'Insta360 X5', withExif: true, size: 1000, page: 1 }),
  });
});
