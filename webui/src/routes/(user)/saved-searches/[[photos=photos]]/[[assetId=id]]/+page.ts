import { loadPersonExclusions } from '#lib/queries/people-preferences.ts';
import { Route } from '#lib/route.ts';
import { authenticate } from '#lib/utils/auth.ts';
import { loadBrowsePreferences } from '#lib/utils/browse-preferences.ts';
import { getFormatter } from '#lib/utils/i18n.ts';
import { redirect } from '@sveltejs/kit';
import type { PageLoad } from './$types';

/** @param event 路由URL用于登录回跳。@returns 页面标题；目录请求错误由页面提供重试，避免整个工作区不可用。 */
export const load = (async ({ url }) => {
  await authenticate(url);
  const ruleId = url.searchParams.get('ruleId');
  if (!ruleId) {
    const folderId = url.searchParams.get('folderId');
    redirect(307, folderId ? Route.albumGroups({ folderId }) : Route.albums());
  }
  const [$t] = await Promise.all([
    getFormatter(),
    loadPersonExclusions(),
    loadBrowsePreferences(`album:smart:${ruleId}`),
  ]);
  return { meta: { title: $t('albums') } };
}) satisfies PageLoad;
