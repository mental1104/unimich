import { loadPersonExclusions } from '#lib/queries/people-preferences.ts';
import { authenticate } from '#lib/utils/auth.ts';
import { loadBrowsePreferences } from '#lib/utils/browse-preferences.ts';
import { getFormatter } from '#lib/utils/i18n.ts';
import type { PageLoad } from './$types';

export const load = (async ({ url }) => {
  await authenticate(url);
  const [$t] = await Promise.all([getFormatter(), loadPersonExclusions(), loadBrowsePreferences('albums')]);

  return {
    meta: {
      title: $t('albums'),
    },
  };
}) satisfies PageLoad;
