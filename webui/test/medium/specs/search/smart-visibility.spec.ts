import { Route } from '#lib/route.ts';
import { expect, test } from '#test/medium/fixtures.ts';

test('手动批量隐藏和恢复只写展示偏好，保留不参与整理的相簿', async ({ page, context, api, data, logger }) => {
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
  const values: Record<string, string> = {};
  const writes: string[] = [];
  page.on('request', (r) => {
    if (r.method() !== 'GET' && r.url().includes('/fork/search-presets')) writes.push(r.url());
  });
  let fail = true;
  await context.route('**/api/fork/browse-preferences/smart-hidden**', (r) => {
    if (r.request().method() === 'GET') return r.fulfill({ json: values });
    if (fail) return r.fulfill({ status: 500 });
    Object.assign(values, r.request().postDataJSON());
    return r.fulfill({ status: 204 });
  });
  const presets = ['猫咪日常', '宠物照片', '餐桌照片'].map((name, i) => ({
    id: String(i),
    name,
    conditions: { tagIds: [String(i)] },
    countsAsOrganized: i !== 2,
  }));
  await context.route('**/api/fork/search-presets/catalog', (r) => r.fulfill({ json: { folders: [], presets } }));
  await context.route('**/api/fork/tags/usage', (r) => r.fulfill({ json: [] }));
  await context.route('**/api/fork/tag-rules', (r) => r.fulfill({ json: [] }));
  await page.goto(Route.tags());
  await page.getByRole('button', { name: '重复与冗余' }).click();
  await page.getByRole('button', { name: /仅用标签/ }).click();
  await expect(page.getByText(/未参与整理，跳过/)).toBeVisible();
  for (const p of presets.slice(0, 2)) await page.getByRole('checkbox', { name: p.name }).check();
  expect(values).toEqual({});
  page.on('dialog', (d) => d.accept());
  const hide = page.getByRole('button', { name: '批量隐藏（2）' });
  await hide.click();
  await expect(page.getByText(/保存失败，已保留选择/)).toBeVisible();
  expect(logger.error).toHaveBeenCalledWith(/500/);
  fail = false;
  await hide.click();
  await expect(page.getByRole('button', { name: '已隐藏 2' })).toBeVisible();
  expect(values).toEqual({ 0: 'true', 1: 'true' });
  await page.reload();
  await page.getByRole('button', { name: '重复与冗余' }).click();
  await page.getByRole('button', { name: '已隐藏 2' }).click();
  for (const p of presets.slice(0, 2)) await page.getByRole('checkbox', { name: p.name }).check();
  await page.getByRole('button', { name: '批量恢复（2）' }).click();
  await expect(page.getByText('暂无符合条件的隐藏相簿')).toBeVisible();
  expect(values).toEqual({ 0: 'false', 1: 'false' });
  expect(writes).toEqual([]);
});

test('隐藏后列表不展示，原链接可恢复', async ({ page, context, api, data }) => {
  api.on({ getForkLocalizedNames: () => ({ json: [] }), searchAssets: () => ({ json: data.searchAssets({}) }) });
  const preset = { id: crypto.randomUUID(), name: '冬日雪景', conditions: { make: 'Camera' } };
  const other = { id: crypto.randomUUID(), name: '夏天', conditions: { make: 'Mobile' } };
  const values: Record<string, string> = {};
  await context.route('**/api/fork/scene-stacks/query', (r) => r.fulfill({ json: { groups: [] } }));
  await context.route('**/api/fork/search-presets/catalog', (r) =>
    r.fulfill({ json: { folders: [], presets: [preset, other] } }),
  );
  await context.route('**/api/fork/browse-preferences/smart-hidden**', (r) => {
    if (r.request().method() === 'GET') return r.fulfill({ json: values });
    Object.assign(values, r.request().postDataJSON());
    return r.fulfill({ status: 204 });
  });
  for (const hide of [true, false]) {
    await page.goto(Route.savedSearches({ ruleId: preset.id }));
    const toggle = page.getByRole('switch', { name: '隐藏展示，继续参与整理' });
    await expect(toggle).toHaveAttribute('aria-checked', String(!hide));
    await toggle.click();
    await expect(toggle).toHaveAttribute('aria-checked', String(hide));
    await page.goto(Route.albums());
    const main = page.getByRole('main');
    await expect(main.getByRole('link', { name: '夏天', exact: true })).toBeVisible();
    await expect(main.getByRole('link', { name: '冬日雪景', exact: true })).toHaveCount(hide ? 0 : 1);
  }
});
