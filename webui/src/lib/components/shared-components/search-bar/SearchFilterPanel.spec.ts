import SearchBarHost from '#lib/components/shared-components/search-bar/SearchBarTestHost.svelte';
import {
  countSearchFilter,
  describeSearchAtom,
  getSearchFilterDefinitions,
  matchesSearchFilter,
  searchRelationshipMode,
} from '#lib/components/shared-components/search-bar/search-filter-definitions.ts';
import { MediaType } from '#lib/constants.ts';
import { authManager } from '#lib/managers/auth-manager.svelte.ts';
import { searchManager } from '#lib/managers/search-manager.svelte.ts';
import { test } from '#test/unit/fixtures.ts';
import { t } from 'svelte-i18n';
import { get } from 'svelte/store';
import { expect } from 'vitest';
import { render } from 'vitest-browser-svelte';
import { page, userEvent } from 'vitest/browser';

const button = (name: string) => page.getByRole('button', { name, exact: true }).last();

test('interprets condition descriptions for discoverability, counting and summaries', () => {
  const definitions = getSearchFilterDefinitions(get(t), { tags: false, ratings: false });
  expect(definitions.some((item) => item.id === 'tags' || item.id === 'rating')).toBe(false);
  expect(new Set(definitions.map((item) => item.id)).size).toBe(definitions.length);
  const expanded = getSearchFilterDefinitions(get(t), { tags: true, ratings: true });
  expect(expanded).toHaveLength(definitions.length + 2);
  const camera = definitions.find((item) => item.id === 'camera')!;
  expect(matchesSearchFilter(camera, 'camera_lens_description')).toBe(true);
  expect(matchesSearchFilter(camera, 'nonexistent')).toBe(false);
  searchManager.reset();
  searchManager.applyPreset({
    make: 'Canon',
    model: 'R5',
    exifConditions: [{ field: 'focalLength', operator: 'gte', value: 85 }],
  });
  expect(countSearchFilter(camera, searchManager.conditionAtoms)).toBe(2);
  const exif = definitions.find((item) => item.id === 'exif')!;
  expect(countSearchFilter(exif, searchManager.conditionAtoms)).toBe(1);
  expect(
    describeSearchAtom(
      searchManager.conditionAtoms.find((atom) => atom.id.startsWith('exif:'))!,
      get(t),
    ),
  ).toContain('85 mm');
  searchManager.reset();
});

test('keeps category names stable, filters the catalog and edits saved conditions immediately', async ({ router }) => {
  await authManager.load();
  searchManager.reset();
  searchManager.applyPreset({ mediaType: MediaType.Image, isFavorite: true });
  searchManager.addCurrentCondition('saved');
  try {
    await render(SearchBarHost);
    await page.getByRole('combobox').click();
    await expect.element(button('image')).not.toBeInTheDocument();
    await page.getByText('media · photos', { exact: true }).click();
    expect(searchManager.effectiveFilter.mediaType).toBe(MediaType.All);
    expect(searchManager.effectiveFilter.display.isFavorite).toBe(true);
    await button('search_panel_more').click();
    const find = page.getByRole('searchbox', { name: 'search_panel_find' });
    await find.fill('camera');
    await userEvent.keyboard('{Enter}');
    expect(router.history).toHaveLength(0);
    await expect.element(button('camera_lens')).toBeVisible();
    await expect.element(button('resolution')).not.toBeInTheDocument();
    await find.fill('nothing-matches');
    await expect.element(page.getByText('search_panel_no_filters')).toBeVisible();
    await find.fill('');
    await button('resolution').click();
    await button('1080P · 1920 × 1080').click();
    await expect.element(button('resolution')).toHaveAccessibleName('resolution');
    expect(searchManager.effectiveFilter.resolution).toBe('1080p');
    await page.getByText('resolution · 1080p', { exact: true }).click();
    expect(searchManager.effectiveFilter.resolution).toBeUndefined();
    expect(searchManager.effectiveFilter.display.isFavorite).toBe(true);
  } finally {
    searchManager.reset();
  }
});

test('validates an exposure draft and includes it when searching without an extra add step', async ({ router }) => {
  await authManager.load();
  searchManager.reset();
  try {
    await render(SearchBarHost);
    await page.getByRole('combobox').click();
    await button('search_panel_more').click();
    await button('search_panel_exposure').click();
    const value = page.getByRole('textbox', { name: '数值', exact: true });
    await value.fill('1/0');
    await page.getByRole('button', { name: 'search', exact: true }).first().click();
    await expect.element(page.getByRole('alert')).toHaveTextContent('search_panel_exif_invalid');
    expect(router.history).toHaveLength(0);
    await value.fill('400');
    await page.getByRole('button', { name: 'search', exact: true }).first().click();
    const query = JSON.parse(router.url.searchParams.get('query')!);
    expect(query.filter.iso).toEqual({ gt: 400 });
    await expect.element(page.getByTestId('search-filter-panel')).not.toBeInTheDocument();
  } finally {
    searchManager.reset();
  }
});

test('describes relationships using unified text, reference images and structured filters', () => {
  searchManager.reset();
  searchManager.setQueryType('metadata');
  expect(searchRelationshipMode(searchManager.effectiveFilter, true)).toBe('all');
  searchManager.setQueryType('smart');
  searchManager.filter.query = 'sample';
  expect(searchRelationshipMode(searchManager.effectiveFilter, true)).toBe('all');
  expect(searchRelationshipMode(searchManager.effectiveFilter, false)).toBe('all');
  searchManager.setQueryType('description');
  expect(searchRelationshipMode(searchManager.effectiveFilter, false)).toBe('all');
  searchManager.filter.queryAssetId = 'reference-image';
  expect(searchRelationshipMode(searchManager.effectiveFilter, true)).toBe('any');
  searchManager.filter.queryAssetId = undefined;
  searchManager.setQueryType('metadata');
  searchManager.addExifCondition({ field: 'iso', operator: 'gte', value: 400 });
  expect(searchRelationshipMode(searchManager.effectiveFilter, false)).toBe('any');
  searchManager.setQueryType('smart');
  searchManager.reset();
});

test('finds the version filter and submits a structured photo search', async ({ router }) => {
  await authManager.load();
  searchManager.reset();
  try {
    await render(SearchBarHost);
    await page.getByRole('combobox').click();
    await button('search_panel_more').click();
    await page.getByRole('searchbox', { name: 'search_panel_find' }).fill('versions');
    await button('media_categories').click();
    await button('photo_versions_over_three').click();
    await page.getByRole('button', { name: 'search', exact: true }).first().click();
    const query = JSON.parse(router.url.searchParams.get('query')!);
    expect(query.filter).toMatchObject({ forkPhotoVersionsOverThree: { eq: true }, type: { eq: 'IMAGE' } });
  } finally {
    searchManager.reset();
  }
});
