import { MediaType } from '#lib/constants.ts';
import { savedSearchSidebarManager } from '#lib/managers/saved-search-sidebar-manager.svelte.ts';
import { searchManager } from '#lib/managers/search-manager.svelte.ts';
import SavedSearchEditor from '#lib/modals/SavedSearchEditor.svelte';
import SearchPresetModal from '#lib/modals/SearchPresetModal.svelte';
import { queryClient } from '#lib/queries/client.ts';
import { searchCatalogQueryKey } from '#lib/queries/search-preset.query.ts';
import { recentAlbumsDropdown } from '#lib/stores/preferences.store.ts';
import { test } from '#test/unit/fixtures.ts';
import { get } from 'svelte/store';
import { afterEach, beforeEach, expect, vi } from 'vitest';
import { render } from 'vitest-browser-svelte';
import { page, userEvent } from 'vitest/browser';

let writes: unknown[];
let readFails: boolean;
let writeFails: boolean;
beforeEach(() => {
  searchManager.reset();
  queryClient.removeQueries({ queryKey: searchCatalogQueryKey });
  writes = [];
  readFails = writeFails = false;
  const original = fetch;
  vi.spyOn(globalThis, 'fetch').mockImplementation(async (input, init) => {
    const request = new Request(input, init);
    const path = new URL(request.url).pathname;
    if (path === '/api/tags') return Response.json([{ id: 'tag', value: '旅行/海边' }]);
    if (path === '/api/fork/album-categories') return Response.json({ categories: [], groups: [] });
    if (!path.startsWith('/api/fork/search-presets')) return original(input, init);
    if (request.method === 'GET') {
      return readFails
        ? new Response(null, { status: 403 })
        : Response.json({ presets: [], folders: [{ id: 'trips', name: 'Trips' }] });
    }
    if (request.method === 'POST') {
      const body = await request.json();
      writes.push(body);
      return writeFails
        ? new Response(null, { status: 500 })
        : Response.json({ id: 'saved', ...body }, { status: 201 });
    }
    throw new Error('Unexpected preset operation');
  });
});
afterEach(async () => {
  await userEvent.keyboard('{Escape}');
  vi.restoreAllMocks();
  searchManager.reset();
  recentAlbumsDropdown.set(false);
  savedSearchSidebarManager.folders.clear();
});

test('saves all effective criteria into the chosen sidebar folder', async ({ settle }) => {
  searchManager.filter.mediaType = MediaType.Video;
  searchManager.addCurrentCondition('Video');
  searchManager.filter.location.country = 'Japan';
  searchManager.addExifCondition({ field: 'iso', operator: 'gte', value: 800 });
  const conditions = searchManager.conditionAtoms;
  const onClose = vi.fn();
  await render(SearchPresetModal, { onClose });
  await page.getByRole('textbox').fill('  Low light  ');
  const folder = page.getByRole('combobox');
  await expect.element(folder).toBeEnabled();
  await folder.selectOptions('trips');
  await page.getByRole('button', { name: 'save', exact: true }).click();
  await settle();
  expect(writes).toEqual([
    {
      method: 'POST',
      name: 'Low light',
      folderId: 'trips',
      conditions: {
        mediaType: 'video',
        country: 'Japan',
        exifConditions: [{ field: 'iso', operator: 'gte', value: 800 }],
      },
    },
  ]);
  expect(onClose).toHaveBeenCalledOnce();
  expect(searchManager.conditionAtoms).toEqual(conditions);
  expect(get(recentAlbumsDropdown)).toBe(true);
  expect(savedSearchSidebarManager.folders.has('trips')).toBe(true);
  await expect.element(page.getByRole('button', { name: 'search_preset_apply' })).not.toBeInTheDocument();
});

test('keeps matching items to organize without changing the search criteria', async ({ settle }) => {
  searchManager.filter.mediaType = MediaType.Video;
  await render(SearchPresetModal, { onClose: vi.fn() });
  await page.getByRole('textbox').fill('Browse videos');
  const toggle = page.getByRole('switch', { name: 'saved_searches_organized' });
  await expect.element(toggle).toBeChecked();
  await toggle.click();
  await page.getByRole('button', { name: 'save', exact: true }).click();
  await settle();
  expect(writes).toEqual([
    {
      method: 'POST',
      name: 'Browse videos',
      folderId: null,
      conditions: { mediaType: 'video' },
      countsAsOrganized: false,
    },
  ]);
});

test('prefills a suggested album without writing until confirmed', async ({ settle }) => {
  await render(SavedSearchEditor, {
    initialName: 'City trip',
    countsAsOrganized: false,
    conditions: { city: 'Kyoto' },
    folders: [],
    onClose: vi.fn(),
  });
  await expect.element(page.getByRole('textbox').first()).toHaveValue('City trip');
  await expect.element(page.getByRole('switch', { name: 'saved_searches_organized' })).not.toBeChecked();
  expect(writes).toEqual([]);
  await page.getByRole('button', { name: 'save', exact: true }).click();
  await settle();
  expect(writes).toEqual([
    { method: 'POST', name: 'City trip', folderId: null, conditions: { city: 'Kyoto' }, countsAsOrganized: false },
  ]);
});

test('cancel preserves the search without writing', async () => {
  searchManager.filter.location.country = 'Japan';
  const onClose = vi.fn();
  await render(SearchPresetModal, { onClose });
  await page.getByRole('textbox').fill('Trip');
  await page.getByRole('button', { name: 'cancel', exact: true }).click();
  expect(writes).toEqual([]);
  expect(onClose).toHaveBeenCalledOnce();
  expect(searchManager.filter.location.country).toBe('Japan');
});

test('requires a loaded catalog and supports ungrouped saves', async ({ settle }) => {
  readFails = true;
  searchManager.filter.query = 'trip';
  const onClose = vi.fn();
  await render(SearchPresetModal, { onClose });
  await page.getByRole('textbox').fill('Trip');
  const save = page.getByRole('button', { name: 'save', exact: true });
  await expect.element(save).toBeDisabled();
  await expect.element(page.getByRole('button', { name: 'retry', exact: true })).toBeVisible();
  readFails = false;
  await page.getByRole('button', { name: 'retry', exact: true }).click();
  await expect.element(save).toBeEnabled();
  await save.click();
  await settle();
  expect(writes).toHaveLength(1);
  expect(writes[0]).toMatchObject({ folderId: null, name: 'Trip' });
  expect(onClose).toHaveBeenCalledOnce();
});

test('failed saves retain the name, folder and search for retry', async ({ settle, logger }) => {
  writeFails = true;
  searchManager.filter.location.country = 'Japan';
  const onClose = vi.fn();
  await render(SearchPresetModal, { onClose });
  await page.getByRole('textbox').fill('Trip');
  const folder = page.getByRole('combobox');
  await expect.element(folder).toBeEnabled();
  await folder.selectOptions('trips');
  const save = page.getByRole('button', { name: 'save', exact: true });
  await save.click();
  await settle();
  expect(logger.error).toHaveBeenCalledWith(/Search preset update failed: 500/);
  expect(onClose).not.toHaveBeenCalled();
  await expect.element(page.getByRole('textbox')).toHaveValue('Trip');
  await expect.element(folder).toHaveValue('trips');
  expect(searchManager.filter.location.country).toBe('Japan');
  writeFails = false;
  await save.click();
  await settle();
  expect(onClose).toHaveBeenCalledOnce();
  expect(writes).toHaveLength(2);
});

test('allows save-only filters without an existing query and keeps ordinary search empty', async ({ settle }) => {
  await render(SearchPresetModal, { onClose: vi.fn() });
  await page.getByRole('textbox').fill('Favorite videos');
  await expect.element(page.getByRole('combobox')).toBeEnabled();
  const save = page.getByRole('button', { name: 'save', exact: true });
  await expect.element(save).toBeDisabled();
  const video = page.getByRole('button', { name: 'video', exact: true });
  await video.click();
  await expect.element(save).toBeEnabled();
  await video.click();
  await expect.element(save).toBeDisabled();
  await video.click();
  await page.getByRole('button', { name: 'favorites', exact: true }).click();
  await page.getByRole('button', { name: '★★★★★', exact: true }).click();
  await save.click();
  await settle();
  expect(writes).toMatchObject([{ conditions: { mediaType: 'video', isFavorite: true, rating: 5 } }]);
  expect(searchManager.conditionAtoms).toEqual([]);
});

test('单标签建议只供参考，继续保存保留草稿条件', async () => {
  const onClose = vi.fn();
  await render(SavedSearchEditor, { folders: [], initialName: '海边旅行', conditions: { tagIds: ['tag'] }, onClose });
  await expect.element(page.getByText(/可直接查看该标签/)).toBeVisible();
  expect(writes).toEqual([]);
  await page.getByRole('button', { name: 'save', exact: true }).click();
  await expect
    .poll(() => writes)
    .toEqual([expect.objectContaining({ name: '海边旅行', conditions: { tagIds: ['tag'] } })]);
});

test('从搜索栏保存时提示已有同名标签，不提前写入', async () => {
  searchManager.filter.mediaType = MediaType.Image;
  await render(SearchPresetModal, { onClose: vi.fn() });
  await page.getByRole('textbox').fill('海边');
  await expect.element(page.getByText(/与标签「旅行\/海边」同名/)).toBeVisible();
  expect(writes).toEqual([]);
});
