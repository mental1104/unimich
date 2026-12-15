import { Route } from '#lib/route.ts';
import { authenticate } from '#lib/utils/auth.ts';
import { getFormatter } from '#lib/utils/i18n.ts';
import { redirect } from '@sveltejs/kit';
import type { PageLoad } from './$types';

export const load = (async ({ url }) => {
  await authenticate(url);
  const theme = url.searchParams.get('theme');
  if (theme === 'snow' || theme === 'portrait') {
    redirect(307, Route.explore(theme === 'snow' ? '雪山' : '人像照片') + '&review=1');
  }
  const $t = await getFormatter();
  return { meta: { title: $t('photography_research.entry') } };
}) satisfies PageLoad;
