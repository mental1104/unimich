import { reviewTopics } from '#lib/components/asset-viewer/photography.ts';
import { framingTopics } from '#lib/queries/framing.query.ts';
import { Route } from '#lib/route.ts';
import { authenticate } from '#lib/utils/auth.ts';
import { getFormatter } from '#lib/utils/i18n.ts';
import { redirect } from '@sveltejs/kit';
import type { PageLoad } from './$types';

const legacyReviewTopics = new Set<string>([...reviewTopics, ...framingTopics]);

export const load = (async ({ url }) => {
  await authenticate(url);
  // 只迁移五个旧复盘标识，保留同名内容专题及大图路由。
  const theme = url.searchParams.get('theme');
  if (url.pathname === Route.explore() && theme && legacyReviewTopics.has(theme)) {
    redirect(307, Route.photography(theme));
  }
  const $t = await getFormatter();
  return { meta: { title: $t('explore') } };
}) satisfies PageLoad;
