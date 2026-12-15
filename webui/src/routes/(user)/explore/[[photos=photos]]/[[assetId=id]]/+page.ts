import { reviewTopics } from '#lib/components/asset-viewer/photography.ts';
import { Route } from '#lib/route.ts';
import { authenticate } from '#lib/utils/auth.ts';
import { getFormatter } from '#lib/utils/i18n.ts';
import { redirect } from '@sveltejs/kit';
import type { PageLoad } from './$types';

const legacyReviewTopics = new Set<string>(reviewTopics);

export const load = (async ({ url, params }) => {
  await authenticate(url);
  const theme = url.searchParams.get('theme');
  if (theme && !params.assetId) {
    if (
      legacyReviewTopics.has(theme) ||
      theme === 'snow' ||
      theme === 'portrait' ||
      theme === 'discovery' ||
      theme === 'analysis'
    )
      redirect(307, Route.photography(theme));
    const name = theme === 'latest' ? 'all' : theme === '山川与雪山' ? '山川' : theme;
    if (name === '人像照片' || name === '雪山') redirect(307, Route.photography(name === '雪山' ? 'snow' : 'portrait'));
    if (name !== theme) redirect(307, Route.explore(name));
  }
  const $t = await getFormatter();
  return { meta: { title: $t('explore') } };
}) satisfies PageLoad;
