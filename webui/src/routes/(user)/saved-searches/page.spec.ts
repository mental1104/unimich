import { MediaType } from '#lib/constants.ts';
import { savedSearchSidebarManager as tree } from '#lib/managers/saved-search-sidebar-manager.svelte.ts';
import { searchManager } from '#lib/managers/search-manager.svelte.ts';
import type { SearchPresetCatalog } from '#lib/queries/search-preset.query.ts';
import { Route } from '#lib/route.ts';
import { test } from '#test/unit/fixtures.ts';
import { afterEach, beforeEach, expect, vi } from 'vitest';
import { page, userEvent } from 'vitest/browser';
import Page from './[[photos=photos]]/[[assetId=id]]/+page.svelte';
import { load } from './[[photos=photos]]/[[assetId=id]]/+page.ts';

let catalog: SearchPresetCatalog;
let writes: { method: string; path: string; body: unknown }[];
let failRead: boolean;
const folderId = '44444444-4444-4444-8444-444444444444';
const ruleId = '55555555-5555-4555-8555-555555555555';

/** 隐藏接口用独立目录桩；官方搜索继续由公共夹具校验请求，规则只显示名称。 */
beforeEach(async () => {
  await page.viewport(1280, 900);
  searchManager.reset();
  tree.expanded = false;
  tree.folders.clear();
  writes = [];
  failRead = false;
  catalog = {
    folders: [{ id: folderId, name: 'Travel' }],
    presets: [
      {
        id: ruleId,
        name: 'Kyoto favorites',
        folderId,
        conditions: { city: 'Kyoto', isFavorite: true, mediaType: MediaType.Image },
      },
      {
        id: '66666666-6666-4666-8666-666666666666',
        name: 'Videos',
        folderId: null,
        conditions: { mediaType: MediaType.Video },
      },
    ],
  };
  const original = fetch;
  vi.spyOn(globalThis, 'fetch').mockImplementation(async (input, init) => {
    const request = new Request(input, init);
    const path = new URL(request.url).pathname;
    if (path === '/api/fork/album-categories') return Response.json({ categories: [], groups: [] });
    if (!path.startsWith('/api/fork/search-presets')) return original(input, init);
    if (request.method === 'GET')
      return failRead
        ? Response.json({}, { status: 503 })
        : Response.json(path.endsWith('/catalog') ? catalog : catalog.presets);
    const body = request.method === 'DELETE' ? undefined : await request.json();
    writes.push({ method: request.method, path, body });
    const id = path.split('/').at(-1)!;
    if (!path.includes('/folders/') && path.endsWith('/position')) {
      const item = catalog.presets.find((p) => p.id === path.split('/').at(-2))!;
      item.folderId = body.folderId;
      return new Response(null, { status: 204 });
    }
    if (path.includes('/folders/') && path.endsWith('/position')) {
      const folderId = path.split('/').at(-2)!;
      const moved = catalog.folders.find((folder) => folder.id === folderId)!;
      catalog.folders = catalog.folders.filter((folder) => folder.id !== folderId);
      const index =
        body.beforeId === null
          ? catalog.folders.length
          : catalog.folders.findIndex((folder) => folder.id === body.beforeId);
      catalog.folders.splice(index, 0, moved);
      return new Response(null, { status: 204 });
    }
    if (path.includes('/folders/')) {
      if (request.method === 'DELETE') {
        catalog.folders = catalog.folders.filter((folder) => folder.id !== id);
        catalog.presets = catalog.presets.map((preset) =>
          preset.folderId === id ? { ...preset, folderId: null } : preset,
        );
      } else
        catalog.folders = catalog.folders.map((folder) => (folder.id === id ? { ...folder, name: body.name } : folder));
    } else {
      switch (request.method) {
        case 'DELETE': {
          catalog.presets = catalog.presets.filter((preset) => preset.id !== id);
          break;
        }
        case 'PATCH': {
          catalog.presets = catalog.presets.map((preset) => (preset.id === id ? { ...preset, ...body } : preset));
          break;
        }
        case 'POST': {
          catalog.presets.push({ id: crypto.randomUUID(), ...body });
          break;
        }
        default: {
          throw new Error('Unexpected preset operation');
        }
      }
    }
    return request.method === 'DELETE'
      ? new Response(null, { status: 204 })
      : Response.json(catalog.presets.find((preset) => preset.id === id) ?? catalog.presets.at(-1));
  });
});
/** 关闭编辑焦点锁并恢复HTTP、全局树和临时搜索状态。 */
afterEach(async () => {
  await userEvent.keyboard('{Escape}');
  vi.restoreAllMocks();
  searchManager.reset();
  tree.expanded = false;
  tree.folders.clear();
});

/** 直接打开规则后右侧立即查询照片，普通浏览没有条件标签，也不修改临时搜索。 */
test('shows photos directly and keeps rule conditions hidden until editing', async ({
  render,
  settle,
  router,
  api,
}) => {
  await router.goto(Route.savedSearches({ ruleId }));
  searchManager.filter.query = 'flowers';
  searchManager.filter.location.country = 'France';
  await render(Page, load);
  await settle();
  await expect.element(page.getByRole('link', { name: 'Kyoto favorites', exact: true })).toBeVisible();
  await expect.element(page.getByRole('link', { name: 'Videos', exact: true })).toBeVisible();
  await expect.element(page.getByText('city · Kyoto', { exact: true })).not.toBeInTheDocument();
  expect(document.querySelector('#search-chips')).toBeNull();
  expect(api.searchAssets).toHaveBeenCalledWith({
    body: expect.objectContaining({ city: 'Kyoto', isFavorite: true, type: 'IMAGE' }),
  });
  expect(searchManager.filter.query).toBe('flowers');
  expect(searchManager.filter.location.country).toBe('France');
  expect(writes).toEqual([]);
  await page.getByRole('button', { name: 'edit', exact: true }).click();
  await expect.element(page.getByRole('dialog').getByText('city · Kyoto', { exact: true })).toBeVisible();
});

/** 展开/折叠入口只影响左栏，不跳到管理页，也不修改图库。 */
test('toggles the rule tree without navigating away from photos', async ({ render, settle, router }) => {
  await router.goto(Route.savedSearches({ ruleId }));
  await render(Page, load);
  await settle();
  const url = router.url.href;
  await page.getByRole('button', { name: 'saved_searches_toggle', exact: true }).click();
  await expect.element(page.getByRole('link', { name: 'Kyoto favorites', exact: true })).not.toBeInTheDocument();
  expect(router.url.href).toBe(url);
  await page.getByRole('button', { name: 'saved_searches_toggle', exact: true }).click();
  await expect.element(page.getByRole('link', { name: 'Kyoto favorites', exact: true })).toBeVisible();
  expect(router.url.href).toBe(url);
  expect(writes).toEqual([]);
});

/** 编辑规则归属时条件完整保留；只有编辑弹框展示条件和删除操作。 */
test('edits and moves the selected rule without exposing condition cards', async ({ render, settle, router }) => {
  await router.goto(Route.savedSearches({ ruleId }));
  await render(Page, load);
  await settle();
  await page.getByRole('button', { name: 'edit', exact: true }).click();
  const dialog = page.getByRole('dialog');
  await dialog.getByRole('textbox').nth(0).fill('Japan photos');
  await dialog.getByRole('combobox', { name: 'saved_searches_folder' }).selectOptions('');
  await dialog.getByRole('button', { name: 'save', exact: true }).click();
  await settle();
  expect(writes[0]).toMatchObject({
    method: 'PATCH',
    body: { name: 'Japan photos', folderId: null, conditions: { city: 'Kyoto', isFavorite: true, mediaType: 'image' } },
  });
  await expect.element(page.getByRole('link', { name: 'Japan photos', exact: true })).toBeVisible();
  expect(document.querySelector('#search-chips')).toBeNull();
});

/** 文件夹删除只在编辑弹框确认，所有规则原样移到左栏未分组区。 */
test('preserves rules when deleting their folder', async ({ render, settle, router }) => {
  await router.goto(Route.savedSearches({ ruleId }));
  await render(Page, load);
  await settle();
  await page.getByRole('button', { name: 'saved_searches_rename_folder: Travel', exact: true }).click();
  const dialog = page.getByRole('dialog');
  await dialog.getByRole('button', { name: 'delete', exact: true }).click();
  expect(writes).toHaveLength(0);
  await dialog.getByRole('button', { name: 'confirm', exact: true }).click();
  await settle();
  expect(writes).toEqual([{ method: 'DELETE', path: `/api/fork/search-presets/folders/${folderId}`, body: undefined }]);
  expect(catalog.presets).toHaveLength(2);
  await expect.element(page.getByRole('link', { name: 'Kyoto favorites', exact: true })).toBeVisible();
});

/** 新建规则保留多个独立EXIF运算符，不需要先打开独立规则管理页。 */
test('creates a rule from the sidebar with independent EXIF bounds', async ({ render, settle, router }) => {
  await router.goto(Route.savedSearches({ ruleId }));
  await render(Page, load);
  await settle();
  await page.getByRole('button', { name: 'saved_searches_new', exact: true }).click();
  const dialog = page.getByRole('dialog');
  await dialog.getByRole('textbox').nth(0).fill('Low light');
  await dialog.getByRole('combobox', { name: 'filter_by' }).selectOptions('iso');
  for (const [operator, value] of [
    ['gte', '800'],
    ['lte', '3200'],
  ]) {
    await dialog.getByRole('combobox', { name: 'saved_searches_operator' }).selectOptions(operator);
    await dialog.getByRole('textbox', { name: 'saved_searches_condition_value' }).fill(value);
    await dialog.getByRole('button', { name: 'saved_searches_add_condition' }).click();
  }
  await dialog.getByRole('button', { name: 'edit: iso ≥ 800' }).click();
  const operator = dialog.getByRole('combobox', { name: 'saved_searches_operator' });
  const value = dialog.getByRole('textbox', { name: 'saved_searches_condition_value' });
  await expect.element(operator).toHaveValue('gte');
  await expect.element(value).toHaveValue('800');
  await operator.selectOptions('lte');
  await dialog.getByRole('button', { name: 'done', exact: true }).click();
  await expect.element(dialog.getByRole('alert')).toBeVisible();
  await operator.selectOptions('gt');
  await value.fill('1000');
  await dialog.getByRole('button', { name: 'save', exact: true }).click();
  await settle();
  expect(writes[0]).toMatchObject({
    method: 'POST',
    body: {
      name: 'Low light',
      conditions: {
        exifConditions: [
          { field: 'iso', operator: 'lte', value: 3200 },
          { field: 'iso', operator: 'gt', value: 1000 },
        ],
      },
    },
  });
});

/** 总览显示规则条件，文字入口导航，箭头独立折叠。 */
test('opens the grouped overview from the sidebar body', async ({ render, settle, router }) => {
  await router.goto(Route.savedSearches());
  await render(Page, load);
  await settle();
  await expect
    .element(page.getByRole('link', { name: 'saved_searches', exact: true }))
    .toHaveAttribute('href', Route.savedSearches());
  await expect.element(page.getByRole('heading', { name: 'Travel', exact: true })).toBeVisible();
  const toolbar = page.getByRole('group', { name: 'album_management_toolbar' });
  await toolbar.getByPlaceholder('search_albums_and_groups').fill('Travel');
  expect(document.querySelectorAll('article')).toHaveLength(1);
  await toolbar.getByText('list', { exact: true }).click();
  await expect.element(page.getByText(/city · Kyoto/)).toBeVisible();
  await toolbar.getByText('covers', { exact: true }).click();
  expect(writes).toEqual([]);
});
/** 恢复自动封面独立写入，不影响并发编辑的条件。 */
test('restores the automatic cover without changing search conditions', async ({ render, settle, router }) => {
  catalog.presets[0].coverAssetId = '77777777-7777-4777-8777-777777777777';
  const conditions = structuredClone(catalog.presets[0].conditions);
  await router.goto(Route.savedSearches({ ruleId }));
  await render(Page, load);
  await settle();
  await page.getByRole('button', { name: 'saved_searches_auto_cover', exact: true }).click();
  await settle();
  expect(writes).toEqual([
    { method: 'PATCH', path: `/api/fork/search-presets/${ruleId}/cover`, body: { assetId: null } },
  ]);
  expect(catalog.presets[0].conditions).toEqual(conditions);
});

/** 文件夹入口只显示该组；折叠不会丢失选中的目录或查询其他分组。 */
test('shows only the requested folder and keeps an empty folder isolated', async ({ render, settle, router }) => {
  await router.goto(Route.savedSearches({ folderId }));
  await render(Page, load);
  await settle();
  const cards = document.querySelectorAll('article');
  expect(cards.length).toBe(1);
  await expect.element(page.getByRole('heading', { name: 'Kyoto favorites', exact: true })).toBeVisible();
  await expect.element(page.getByRole('heading', { name: 'Videos', exact: true })).not.toBeInTheDocument();
  await expect.element(page.getByRole('link', { name: 'Travel', exact: true })).toHaveAttribute('aria-current', 'page');
  expect(writes).toEqual([]);
});
/** 排序只更新目录锚点，规则条件和所属文件夹保持原样。 */
test('moves a folder without rewriting its rules', async ({ render, settle, router }) => {
  const second = '77777777-7777-4777-8777-777777777777';
  catalog.folders.push({ id: second, name: 'Steam games' });
  const rules = structuredClone(catalog.presets);
  await router.goto(Route.savedSearches({ folderId: second }));
  await render(Page, load);
  await settle();
  await expect.element(page.getByText('saved_searches_empty_folder', { exact: true })).toBeVisible();
  await page.getByRole('button', { name: 'saved_searches_folder_up', exact: true }).click();
  await settle();
  expect(writes).toEqual([
    { method: 'PATCH', path: `/api/fork/search-presets/folders/${second}/position`, body: { beforeId: folderId } },
  ]);
  expect(catalog.folders.map((folder) => folder.id)).toEqual([second, folderId]);
  expect(catalog.presets).toEqual(rules);
});
/** 无效目录不退回到全部规则，避免展示无关结果。 */
test('does not fall back to all rules for an unknown folder', async ({ render, settle, router }) => {
  await router.goto(Route.savedSearches({ folderId: 'missing' }));
  await render(Page, load);
  await settle();
  await expect.element(page.getByText('saved_searches_folder_missing', { exact: true })).toBeVisible();
  expect(document.querySelectorAll('article').length).toBe(0);
});

test('moves only selected smart albums without rewriting their conditions', async ({ render, settle, router }) => {
  await router.goto(Route.savedSearches());
  const conditions = structuredClone(catalog.presets[0].conditions);
  await render(Page, load);
  await settle();
  const toolbar = page.getByRole('group', { name: 'album_management_toolbar' });
  await toolbar.getByRole('button', { name: 'select_albums', exact: true }).click();
  await page.getByTestId('smart-album-card').getByRole('link', { name: 'Kyoto favorites' }).click();
  await toolbar.getByRole('combobox').selectOptions('');
  await toolbar.getByRole('button', { name: 'move (1)' }).click();
  await settle();
  expect(writes).toEqual([
    { method: 'PATCH', path: `/api/fork/search-presets/${ruleId}/position`, body: { folderId: null, beforeId: null } },
  ]);
  expect(catalog.presets[0].conditions).toEqual(conditions);
});
