import { getManagedPeople } from '#lib/queries/people-directory.ts';
import { authenticate } from '#lib/utils/auth.ts';
import type { PageLoad } from './$types';

export const load = (async ({ url }) => {
  await authenticate(url);

  const hiddenOnly = url.searchParams.get('isHidden') === 'true';
  const people = await getManagedPeople(hiddenOnly);

  return {
    people,
    hiddenOnly,
  };
}) satisfies PageLoad;
