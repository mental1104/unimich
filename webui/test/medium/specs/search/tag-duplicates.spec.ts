import { Route } from '#lib/route.ts';
import { expect, test } from '#test/medium/fixtures.ts';

test('只读检查区分单标签和类型限定，创建时提示近义标签', async ({ page, context, api, data }, info) => {
  api.on({ getForkLocalizedNames: () => ({ json: [] }), searchAssetStatistics: () => ({ json: { total: 5 } }) });
  const time = '2026-12-01T00:00:00Z';
  data.addTags(
    ['自然/猫咪', '宠物/猫猫', '生活/饮食'].map((value, i) => ({
      name: value.split('/', 2)[1],
      value,
      id: String(i),
      createdAt: time,
      updatedAt: time,
    })),
  );
  const writes: string[] = [];
  page.on('request', (r) => {
    if (
      ['DELETE', 'PATCH', 'PUT', 'POST'].includes(r.method()) &&
      /\/api\/(tags|fork\/(tag-rules|search-presets))/.test(r.url())
    )
      writes.push(r.url());
  });
  await context.route('**/api/fork/search-presets/catalog', (r) =>
    r.fulfill({
      json: {
        folders: [],
        presets: [
          { id: 'a', name: '猫咪日常', conditions: { tagIds: ['0'] } },
          { id: 'b', name: '餐桌照片', conditions: { tagIds: ['2'], mediaType: 'image' } },
          { id: 'c', name: '深圳街景', conditions: { city: '深圳' } },
        ],
      },
    }),
  );
  await context.route('**/api/fork/tags/usage', (r) => r.fulfill({ json: [] }));
  await context.route('**/api/fork/tag-rules', (r) =>
    r.fulfill({ json: [{ id: 'r', name: '深圳', tagId: '1', conditions: { city: '深圳' }, enabled: true }] }),
  );
  await page.setViewportSize({ width: 1280, height: 1200 });
  await page.goto(Route.tags());
  await page.getByRole('button', { name: '重复与冗余' }).click();
  await expect(page.getByRole('button', { name: '仅用标签 1' })).toBeVisible();
  await expect(page.getByRole('button', { name: '富化规则 1' })).toBeVisible();
  expect(api.searchAssetStatistics).not.toHaveBeenCalled();
  await page.getByRole('button', { name: '核对数量' }).click();
  await expect(page.getByText(/两者均为 5 项/)).toBeVisible();
  expect(api.searchAssetStatistics).toHaveBeenCalledWith({ body: { visibility: 'timeline', tagIds: ['2'] } });
  expect(api.searchAssetStatistics).toHaveBeenCalledWith({
    body: { visibility: 'timeline', tagIds: ['2'], type: 'IMAGE' },
  });
  await page
    .getByRole('button', { name: /全部标签/ })
    .locator('../..')
    .screenshot({ path: info.outputPath('review.png') });
  await page.getByRole('button', { name: '标签相近 1' }).click();
  await expect(page.getByText(/请核对分类语境/)).toBeVisible();
  await page
    .getByRole('button', { name: /create_tag|Create tag|创建标签/i })
    .first()
    .click();
  await page.getByRole('dialog').getByRole('textbox').fill('猫');
  await expect(page.getByRole('dialog').getByText(/自然\/猫咪.*近义/)).toBeVisible();
  expect(writes).toEqual([]);
});
