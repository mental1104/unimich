import { getAlbumInfoQuery } from '#lib/queries/album.query.ts';
import { queryClient } from '#lib/queries/client.ts';
import { getUserConfigQuery } from '#lib/queries/config-user.query.ts';
import { loadPersonExclusions } from '#lib/queries/people-preferences.ts';
import type { ResearchQuery } from '#lib/queries/photography.query.ts';
import { getSearchCatalogQuery } from '#lib/queries/search-preset.query.ts';
import { Route } from '#lib/route.ts';
import { authenticate } from '#lib/utils/auth.ts';
import { loadBrowsePreferences } from '#lib/utils/browse-preferences.ts';
import { getFormatter } from '#lib/utils/i18n.ts';
import { normalizeLegacyDescriptionSearch } from '#lib/utils/search-mode.ts';
import { error, redirect } from '@sveltejs/kit';
import type { PageLoad } from './$types';

export const load = (async ({ url }) => {
  await authenticate(url);
  const key = url.searchParams.get('within') ?? undefined;
  const rawQuery = url.searchParams.get('query');
  const config = await queryClient.query(getUserConfigQuery());
  if (rawQuery && config.machineLearning.clip.enabled) {
    // 升级旧网页地址；明确的备注字段检索由结构化 filter.description 表达。
    const normalized = normalizeLegacyDescriptionSearch(JSON.parse(rawQuery));
    if (normalized) redirect(307, Route.search(normalized, key));
  }
  const $t = await getFormatter();

  let photography: ResearchQuery | undefined;
  const raw = url.searchParams.get('photography');
  if (raw !== null) {
    try {
      const { x, y, from, to, filters, selection } = JSON.parse(raw);
      const valid = (items: unknown, max: number) =>
        Array.isArray(items) &&
        items.length <= max &&
        items.every((f) => typeof f?.field === 'string' && typeof f.bucket === 'string') &&
        new Set(items.map((f) => f.field)).size === items.length;
      if (
        !x ||
        typeof x !== 'string' ||
        [y, from, to].some((v) => !(v === undefined || typeof v === 'string')) ||
        !valid(filters, 12) ||
        !valid(selection, 2) ||
        key ||
        rawQuery
      )
        throw new Error('Invalid photography scope');
      photography = { x, y, from, to, filters, selection, sort: 'random', seed: '', limit: 48, offset: 0 };
    } catch {
      error(400, $t('search_scope_unavailable'));
    }
  }
  let scope;
  if (key !== undefined) {
    const match = /^(album|rule):([\w-]+)$/.exec(key);
    if (!match) error(400, $t('search_scope_unavailable'));
    const [, kind, id] = match;
    await loadBrowsePreferences(kind === 'album' ? `album:${id}` : `album:smart:${id}`);
    if (kind === 'album') {
      const album = await queryClient.query({ ...getAlbumInfoQuery(id), staleTime: 60_000 });
      scope = { key, name: album.albumName || $t('album'), albumId: id };
    } else {
      const [catalog] = await Promise.all([queryClient.query(getSearchCatalogQuery()), loadPersonExclusions()]);
      const preset = catalog.presets.find((p) => p.id === id);
      if (!preset) error(404, $t('search_scope_unavailable'));
      scope = { key, name: preset.name, preset };
    }
  }
  return {
    photography,
    scope,
    meta: {
      title: $t('search'),
    },
  };
}) satisfies PageLoad;
