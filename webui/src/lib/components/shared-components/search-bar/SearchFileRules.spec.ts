import SearchBarHost from '#lib/components/shared-components/search-bar/SearchBarTestHost.svelte';
import { authManager } from '#lib/managers/auth-manager.svelte.ts';
import { searchManager } from '#lib/managers/search-manager.svelte.ts';
import { unifiedTextQuery } from '#lib/queries/unified-search.query.ts';
import { test } from '#test/unit/fixtures.ts';
import { expect } from 'vitest';
import { render } from 'vitest-browser-svelte';
import { page } from 'vitest/browser';

const button = (name: string) => page.getByRole('button', { name, exact: true }).last();
test('combines independent file rules with text and restores them after saving, refresh and removal', () => {
  searchManager.reset();
  try {
    searchManager.filter.query = 'battle';
    searchManager.applyPreset({
      fileName: { operator: 'contains', values: ['GameA_', 'GameB_'] },
      directory: { path: '/library/Steam', recursive: true },
    });
    const original = searchManager.query;
    expect(original.filter?.or).toEqual([
      { originalFileName: { like: String.raw`GameA\_` } },
      { originalFileName: { like: String.raw`GameB\_` } },
    ]);
    const unified = unifiedTextQuery(original);
    expect(unified?.query).toBe('battle');
    expect(unified?.filter?.or).toEqual(original.filter?.or);
    const saved = searchManager.conditionAtoms;
    searchManager.addCurrentCondition('files');
    expect(searchManager.query).toEqual(original);
    const serialized = JSON.stringify(original);
    searchManager.setQuery(JSON.parse(serialized));
    expect(searchManager.conditionAtoms).toEqual(saved);
    searchManager.removeConditionAtom('fileName');
    expect(searchManager.effectiveFilter.directory?.path).toBe('/library/Steam');
    expect(searchManager.effectiveFilter.query).toBe('battle');
    expect(searchManager.query.filter?.or).toBeUndefined();
  } finally {
    searchManager.reset();
  }
});

test('edits file and directory criteria without replacing the main search text', async ({ api, router }) => {
  api.on({ getUniqueOriginalPaths: () => ({ json: ['/library/Steam'] }) });
  await authManager.load();
  searchManager.reset();
  searchManager.filter.query = 'battle';
  try {
    await render(SearchBarHost);
    await page.getByRole('combobox').click();
    await button('search_panel_more').click();
    await button('search_file_name').click();
    const values = page.getByRole('textbox', { name: 'search_file_values' });
    await values.fill('GameA_\nGameB_');
    expect(searchManager.effectiveFilter.fileName).toEqual({ operator: 'startsWith', values: ['GameA_', 'GameB_'] });
    await button('search_directory').click();
    const path = page.getByRole('combobox', { name: 'search_directory_path' });
    await path.fill('/library/Steam');
    expect(searchManager.effectiveFilter.directory).toEqual({ path: '/library/Steam', recursive: true });
    await page.getByRole('checkbox', { name: 'search_directory_recursive' }).click();
    await page.getByRole('button', { name: 'search', exact: true }).first().click();
    const query = JSON.parse(router.url.searchParams.get('query')!);
    expect(query.query).toBe('battle');
    expect(query.filter.originalPath).toEqual({ startsWith: '/library/Steam/', notLike: '/library/Steam/%/%' });
    expect(query.filter.or).toHaveLength(2);
  } finally {
    searchManager.reset();
  }
});

test('blocks a search with invalid file criteria and allows clearing the field', async ({ router }) => {
  await authManager.load();
  searchManager.reset();
  try {
    await render(SearchBarHost);
    await page.getByRole('combobox').click();
    await button('search_panel_more').click();
    await button('search_file_name').click();
    const values = page.getByRole('textbox', { name: 'search_file_values' });
    await values.fill('a'.repeat(257));
    await page.getByRole('button', { name: 'search', exact: true }).first().click();
    expect(router.history).toHaveLength(0);
    await expect.element(page.getByRole('alert')).toHaveTextContent('search_file_invalid');
    await values.fill('');
    await expect.element(page.getByRole('alert')).not.toBeInTheDocument();
    expect(searchManager.effectiveFilter.fileName).toBeUndefined();
  } finally {
    searchManager.reset();
  }
});
