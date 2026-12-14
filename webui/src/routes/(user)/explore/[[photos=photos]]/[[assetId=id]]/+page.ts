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
  // 旧浏览链接切换到新专题时保留正在查看的照片。
  if (theme === 'latest' || theme === '山川与雪山') {
    redirect(307, Route.explore(theme === 'latest' ? 'all' : '山川', params.assetId));
  }
  if (url.pathname === Route.explore()) {
    if (theme === 'snow' || theme === 'portrait') {
      redirect(307, Route.explore(theme === 'snow' ? '雪山' : '人像照片') + '&review=1');
    }
    if (theme && legacyReviewTopics.has(theme)) redirect(307, Route.photography(theme));
  }
  const $t = await getFormatter();
  return { meta: { title: $t('explore') } };
}) satisfies PageLoad;
