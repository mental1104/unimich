import SearchBarHost from '#lib/components/shared-components/search-bar/SearchBarTestHost.svelte';
import { authManager } from '#lib/managers/auth-manager.svelte.ts';
import { searchManager } from '#lib/managers/search-manager.svelte.ts';
import { factory } from '#test/common/factories.ts';
import { test } from '#test/unit/fixtures.ts';
import { SearchSuggestionType } from '@immich/sdk';
import { expect } from 'vitest';
import { render } from 'vitest-browser-svelte';
import { page } from 'vitest/browser';

const button = (name: string) => page.getByRole('button', { name, exact: true }).last();

// 从实际入口确认取消后，条件摘要与请求都不残留该条件。
test('keeps media in the save dialog and toggles resolution and album criteria', async ({ router }) => {
  await authManager.load();
  searchManager.reset();
  try {
    await render(SearchBarHost);
    await page.getByRole('combobox').click();
    await expect.element(button('all')).not.toBeInTheDocument();
    await button('search_panel_more').click();
    for (const label of ['image', 'video', 'media', 'favorites', 'rating'])
      await expect.element(button(label)).not.toBeInTheDocument();
    await button('resolution').click();
    await expect.element(button('all')).not.toBeInTheDocument();
    const resolution = page.getByRole('button', { name: /1080P.*1920/ });
    await resolution.click();
    expect(searchManager.filter.resolution).toBe('1080p');
    await resolution.click();
    expect(searchManager.filter.resolution).toBeUndefined();
    await button('albums').click();
    await expect.element(button('search_filter_display_option_all_albums')).not.toBeInTheDocument();
    for (const [name, value] of [
      ['search_filter_display_option_in_album', 'in'],
      ['search_filter_display_option_not_in_album', 'notIn'],
    ]) {
      await button(name).click();
      expect(searchManager.filter.display.albumStatus).toBe(value);
      await button(name).click();
      expect(searchManager.filter.display.albumStatus).toBe('all');
    }
    expect(searchManager.conditionAtoms).toEqual([]);
    await button('search').click();
    expect(router.url.searchParams.has('type')).toBe(false);
    expect(router.url.searchParams.has('resolution')).toBe(false);
    expect(router.url.searchParams.has('isNotInAlbum')).toBe(false);
  } finally {
    searchManager.reset();
  }
});

test('toggles device aliases and camera hierarchy while preserving unrelated criteria', async ({ api }) => {
  api.on({
    getSearchSuggestions: ({ params }) => ({
      json:
        {
          [SearchSuggestionType.CameraMake]: ['Canon', 'NIKON'],
          [SearchSuggestionType.CameraModel]: ['Canon R5', 'AC004', 'DJI OsmoAction5 Pro'],
          [SearchSuggestionType.CameraLensModel]: ['Canon EF 50mm'],
        }[
          params.$type as
            SearchSuggestionType.CameraMake | SearchSuggestionType.CameraModel | SearchSuggestionType.CameraLensModel
        ] ?? [],
    }),
  });
  await authManager.load();
  searchManager.reset();
  searchManager.filter.display.isFavorite = true;
  try {
    await render(SearchBarHost);
    await page.getByRole('combobox').click();
    await button('search_panel_more').click();
    await button('capture_device').click();
    await expect.element(button('all')).not.toBeInTheDocument();
    const device = button('DJI Action 5 Pro');
    await device.click();
    expect(searchManager.filter.deviceModels).toEqual(['AC004', 'DJI OsmoAction5 Pro']);
    await device.click();
    expect(searchManager.filter.deviceModels).toBeUndefined();
    await button('camera_lens').click();
    await expect.element(button('all')).not.toBeInTheDocument();
    await button('Canon').click();
    await button('Canon R5').click();
    await button('Canon EF 50mm').click();
    await button('Canon EF 50mm').click();
    expect(searchManager.filter.camera).toEqual({ make: 'Canon', model: 'Canon R5', lensModel: undefined });
    await button('Canon EF 50mm').click();
    await button('Canon R5').click();
    expect(searchManager.filter.camera).toEqual({ make: 'Canon', model: undefined });
    await button('Canon R5').click();
    await button('Canon EF 50mm').click();
    await button('Canon').click();
    expect(searchManager.filter.camera).toEqual({ make: undefined });
    expect(searchManager.filter.display.isFavorite).toBe(true);
  } finally {
    searchManager.reset();
  }
});

test('toggles location options including unknown and toggles tags from the picker', async ({ api }) => {
  api.on({
    getMyPreferences: () => ({ json: factory.preferences({ tags: { enabled: true, sidebarWeb: false } }) }),
    getAllTags: () => ({ json: [factory.tag({ id: 'tag-a', value: 'Sample' })] }),
    getForkLocalizedNames: () => ({ json: [] }),
    getSearchSuggestions: () => ({ json: ['Sample', ''] }),
  });
  await authManager.load();
  searchManager.reset();
  try {
    await render(SearchBarHost);
    await page.getByRole('combobox').click();
    await button('places').click();
    const input = page.getByRole('combobox', { name: 'search_location_name' });
    for (const name of ['country', 'state', 'city'] as const) {
      for (const label of ['Sample', 'unknown']) {
        await input.fill(label);
        const option = page.getByRole('option', { name: label + ' ' + name, exact: true });
        await option.click();
        expect(searchManager.filter.location[name]).toBe(label === 'unknown' ? '' : label);
        await option.click();
        expect(searchManager.filter.location[name]).toBeUndefined();
      }
    }
    expect(searchManager.filter.location).toEqual({ country: undefined, state: undefined, city: undefined });
    await button('search_panel_more').click();
    await button('tags').click();
    const tags = page.getByRole('combobox').last();
    await tags.click();
    await page.getByRole('option', { name: 'Sample', exact: true }).click();
    expect(searchManager.filter.tagIds?.has('tag-a')).toBe(true);
    await tags.click();
    await page.getByRole('option', { name: 'Sample', exact: true }).click();
    expect(searchManager.filter.tagIds?.size).toBe(0);
    expect(searchManager.conditionAtoms).toEqual([]);
  } finally {
    searchManager.reset();
  }
});

test('searches by paired pixel dimensions and restores them', async () => {
  await authManager.load();
  searchManager.reset();
  try {
    await render(SearchBarHost);
    await page.getByRole('combobox').click();
    await button('search_panel_more').click();
    await button('pixel_size').click();
    await page.getByRole('textbox', { name: 'width', exact: true }).fill('1179');
    await page.getByRole('textbox', { name: 'height', exact: true }).fill('2556');
    await page.getByRole('checkbox', { name: 'pixel_rotate' }).click();
    const query = searchManager.query;
    expect(query.filter).toMatchObject({ forkPixelSize: { in: ['1179x2556:rotate'] } });
    searchManager.setQuery(query);
    expect(searchManager.filter.pixelSizes).toEqual(['1179x2556:rotate']);
    searchManager.removeConditionAtom('pixelSizes');
    expect(searchManager.query.filter).toBeUndefined();
  } finally {
    searchManager.reset();
  }
});
