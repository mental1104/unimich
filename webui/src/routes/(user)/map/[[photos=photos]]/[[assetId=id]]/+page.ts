import { authenticate } from '#lib/utils/auth.ts';
import { loadBrowsePreferences } from '#lib/utils/browse-preferences.ts';
import { getFormatter } from '#lib/utils/i18n.ts';
import type { PageLoad } from './$types';

export const load = (async ({ url }) => {
  await authenticate(url);
  const [$t] = await Promise.all([getFormatter(), loadBrowsePreferences('map')]);

  return {
    meta: {
      title: $t('map'),
    },
  };
}) satisfies PageLoad;
