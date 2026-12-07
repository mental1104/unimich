import { authManager } from '#lib/managers/auth-manager.svelte.ts';
import { queryClient } from '#lib/queries/client.ts';
import { getMediaAiReviewQuery } from '#lib/queries/media-ai-review.query.ts';
import { authenticate } from '#lib/utils/auth.ts';
import { getFormatter } from '#lib/utils/i18n.ts';
import type { PageLoad } from './$types';

/** 使用 Immich 登录页处理直接链接，并预载当前用户的快照可用状态。 */
export const load = (async ({ url }) => {
  await authenticate(url);
  await queryClient.query(getMediaAiReviewQuery(authManager.user.id));
  const $t = await getFormatter();
  return { meta: { title: $t('media_ai_review') } };
}) satisfies PageLoad;
