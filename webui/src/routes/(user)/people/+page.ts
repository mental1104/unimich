import { QueryParameter } from '#lib/constants.ts';
import {
  getOrderedPeople as getAllPeople,
  loadPeopleHeadings,
  loadPeopleOrder,
  loadPersonExclusions,
} from '#lib/queries/people-preferences.ts';
import { Route } from '#lib/route.ts';
import type { PeopleFilter } from '#lib/types.ts';
import { authenticate } from '#lib/utils/auth.ts';
import { browsePreferences } from '#lib/utils/browse-preferences.ts';
import { encodeRatings } from '#lib/utils/browse-ratings.ts';
import { getFormatter } from '#lib/utils/i18n.ts';
import { redirect } from '@sveltejs/kit';
import type { PageLoad } from './$types';

export const load = (async ({ url }) => {
  // 保留已有列表深链，默认入口直接由图谱路由鉴权加载。
  if (!url.search) redirect(307, Route.peopleGraph());
  await authenticate(url);
  const ignored = url.searchParams.get('peopleSort') === 'ignored';
  const custom = !ignored && url.searchParams.get('peopleSort') !== 'recent';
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

  const pageSize = 100;
  const requested = Number(url.searchParams.get('peoplePage'));
  let current = Number.isSafeInteger(requested) && requested > 0 && requested <= 1_000_000 ? requested : 1;
  const fetchPage = (page: number) =>
    getAllPeople(
      { withHidden: false, ...filter, ratings: encodeRatings(ratings), page, size: custom ? 500 : pageSize },
      custom,
      ignored,
    );
  let people = await fetchPage(custom ? 1 : current);
  let batches = 1;
  if (custom) {
    // 服务端将所有可见分组排在未分组前。按实际返回的成员计数，避免已隐藏或被评分过滤的标题占位。
    const seen = new Set(people.people.map((p) => p.id));
    const ungrouped = (person: (typeof people.people)[number]) =>
      !person.isHidden && (headings?.titles[person.id] ?? '') === '';
    let count = people.people.filter((person) => ungrouped(person)).length;
    while (people.hasNextPage && count < current * pageSize) {
      const next = await fetchPage(++batches);
      const fresh = next.people.filter((p) => !seen.has(p.id));
      if (fresh.length === 0 && next.hasNextPage) throw new Error('People pagination did not advance');
      for (const person of fresh) seen.add(person.id);
      count += fresh.filter((person) => ungrouped(person)).length;
      people = { ...next, people: [...people.people, ...fresh] };
    }
  } else {
    const last = Math.max(1, Math.ceil((people.total - people.hidden) / pageSize));
    if (current > last) {
      current = last;
      people = await fetchPage(current);
    }
  }
  const $t = await getFormatter();

  return {
    current,
    pageSize,
    batches,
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
