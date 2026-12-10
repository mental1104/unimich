import { authenticate } from '#lib/utils/auth.ts';
import { getFormatter } from '#lib/utils/i18n.ts';
import type { PageLoad } from './$types';

/** @param event 路由URL用于登录回跳。@returns 页面标题；目录请求错误由页面提供重试，避免整个工作区不可用。 */
export const load = (async ({ url }) => {
  await authenticate(url);
  const $t = await getFormatter();
  return { meta: { title: $t('saved_searches') } };
}) satisfies PageLoad;
