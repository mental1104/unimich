import { queryClient } from '#lib/queries/client.ts';
import { getUserConfigQuery } from '#lib/queries/config-user.query.ts';
import { Route } from '#lib/route.ts';
import { authenticate } from '#lib/utils/auth.ts';
import { getFormatter } from '#lib/utils/i18n.ts';
import { normalizeLegacyDescriptionSearch } from '#lib/utils/search-mode.ts';
import { redirect } from '@sveltejs/kit';
import type { PageLoad } from './$types';

export const load = (async ({ url }) => {
  await authenticate(url);
  const rawQuery = url.searchParams.get('query');
  const config = await queryClient.query(getUserConfigQuery());
  if (rawQuery && config.machineLearning.clip.enabled) {
    // 升级旧网页地址；明确的备注字段检索由结构化 filter.description 表达。
    const normalized = normalizeLegacyDescriptionSearch(JSON.parse(rawQuery));
    if (normalized) redirect(307, Route.search(normalized));
  }
  const $t = await getFormatter();

  return {
    meta: {
      title: $t('search'),
    },
  };
}) satisfies PageLoad;
