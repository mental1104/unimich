import { QueryParameter } from '#lib/constants.ts';
import {
  getOrderedPeople as getAllPeople,
  loadPeopleHeadings,
  loadPeopleOrder,
  loadPersonExclusions,
} from '#lib/queries/people-preferences.ts';
import type { PeopleFilter } from '#lib/types.ts';
import { authenticate } from '#lib/utils/auth.ts';
import { browsePreferences } from '#lib/utils/browse-preferences.ts';
import { encodeRatings } from '#lib/utils/browse-ratings.ts';
import { getFormatter } from '#lib/utils/i18n.ts';
import type { PageLoad } from './$types';

export const load = (async ({ url }) => {
  await authenticate(url);
  const ignored = url.searchParams.get('peopleSort') === 'ignored';
  const custom = url.searchParams.get('peopleSort') === 'custom';
  const [headings] = await Promise.all([
    custom ? loadPeopleHeadings() : undefined,
    custom && loadPeopleOrder(),
    loadPersonExclusions(),
  ]);

  const getBoolean = (key: QueryParameter) => {
    const value = url.searchParams.get(key);
    return value === null ? undefined : value === 'true';
  };

  const filter: PeopleFilter = {
    sharedById: url.searchParams.get(QueryParameter.SHARED_BY_ID) ?? undefined,
    sharedWithId: url.searchParams.get(QueryParameter.SHARED_WITH_ID) ?? undefined,
    isFavorite: getBoolean(QueryParameter.IS_FAVORITE),
    name: url.searchParams.get(QueryParameter.SEARCHED_PEOPLE) ?? undefined,
  };
  const ratings = ignored ? [] : browsePreferences('people').ratings(url.searchParams.get('ratings'));
  const people = await getAllPeople({ withHidden: false, ...filter, ratings: encodeRatings(ratings) }, custom, ignored);
  const $t = await getFormatter();

  return {
    ignored,
    custom,
    headings,
    ratings,
    people,
    filter,
    meta: {
      title: $t(ignored ? 'ignored_people' : 'people'),
    },
  };
}) satisfies PageLoad;
