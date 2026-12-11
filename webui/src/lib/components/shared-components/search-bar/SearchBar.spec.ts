import SearchBarHost from '#lib/components/shared-components/search-bar/SearchBarTestHost.svelte';
import { authManager } from '#lib/managers/auth-manager.svelte.ts';
import { searchManager } from '#lib/managers/search-manager.svelte.ts';
import { test } from '#test/unit/fixtures.ts';
import { expect } from 'vitest';
import { render } from 'vitest-browser-svelte';
import { page } from 'vitest/browser';

test('shows save only for effective criteria and removes the registry shortcut', async () => {
  await authManager.load();
  searchManager.reset();
  try {
    await page.viewport(1280, 800);
    await render(SearchBarHost);
    await expect
      .element(page.getByRole('button', { name: 'search_preset_register', exact: true }))
      .not.toBeInTheDocument();
    const input = page.getByRole('combobox');
    await input.click();
    const save = page.getByRole('button', { name: 'search_panel_save', exact: true });
    await expect.element(save).not.toBeInTheDocument();
    await input.fill('IMG_1234');
    await expect.element(save).toBeVisible();
    await input.fill('');
    await expect.element(save).not.toBeInTheDocument();
    searchManager.filter.location.country = 'Japan';
    await expect.element(save).toBeVisible();
    await page.getByRole('button', { name: 'clear_all', exact: true }).click();
    await expect.element(save).not.toBeInTheDocument();
  } finally {
    searchManager.reset();
  }
});
