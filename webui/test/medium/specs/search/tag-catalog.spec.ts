import { Route } from '#lib/route.ts';
import { expect, test } from '#test/medium/fixtures.ts';

test('标签按嵌套规则和来源筛选，机器命中与同名标签分开', async ({ page, context, data, api }, info) => {
  api.on({ getForkLocalizedNames: () => ({ json: [] }) });
  const time = '2026-12-01T00:00:00Z';
  data.addTags(
    ['海边', '山林', '城市', '日落', '骑行'].map((name, index) => ({
      id: String(index),
      name,
      value: index === 0 ? '旅行/广东/海边' : name,
      createdAt: time,
      updatedAt: time,
    })),
  );
  await context.route('**/api/fork/search-presets/catalog', (r) =>
    r.fulfill({
      json: {
        folders: [{ id: 'f', name: '旅行' }],
        presets: [
          {
            name: '海岛假期',
            id: 'p',
            folderId: 'f',
            conditions: { anyOf: [{ tagIds: ['0'] }, { tagIds: ['0', '3'] }] },
          },
        ],
      },
    }),
  );
  await context.route('**/api/fork/tags/usage', (r) =>
    r.fulfill({
      json: [
        { id: '0', source: 'unknown', count: 345 },
        { id: '1', source: 'manual', count: 14 },
        { id: '2', source: 'api', count: 12 },
        { id: '3', source: 'unknown', count: 59 },
        { id: '4', source: 'manual', count: 3 },
        { id: 'coast', dagNode: 'semantic', source: 'clip', concept: '海边', count: 87 },
      ],
    }),
  );
  await context.route('**/api/fork/tag-rules', (r) =>
    r.fulfill({ json: [{ id: 'r', name: '山景', tagId: '1', matches: 3, dagNode: 'enrichment', conditions: {} }] }),
  );
  await page.goto(Route.tags());
  const mixed = page.getByRole('link', { name: /山林/ });
  await expect(mixed).toContainText('DAG 孵化');
  await expect(mixed).toContainText('手动标注');
  const details = page.getByRole('button', { name: '详情 旅行/广东/海边' });
  await expect(page.getByText('旅行 · 海岛假期')).toHaveCount(0);
  await expect(page.getByRole('link', { name: '海边', exact: true })).toHaveAttribute(
    'href',
    Route.tags({ path: '旅行/广东/海边' }),
  );
  await page.getByLabel('标签分类').selectOption('旅行');
  await expect(page.getByText('山林', { exact: true })).toHaveCount(0);
  await page.getByRole('button', { name: '清除筛选' }).click();
  await details.click();
  await expect(page.getByText('旅行 · 海岛假期')).toHaveCount(1);
  await expect(page.getByText('旅行/广东/海边', { exact: true })).toBeVisible();
  await details.click();
  await expect(page.getByText('345')).toBeVisible();
  await page.screenshot({ path: info.outputPath('tags.png') });
  await page.getByLabel('标签来源').selectOption('manual');
  await expect(page.getByText('海边', { exact: true })).toHaveCount(0);
  await page.getByRole('button', { name: /未被引用/ }).click();
  await expect(page.getByText('山林', { exact: true })).toBeVisible();
  await expect(page.getByText('日落', { exact: true })).toHaveCount(0);
  await page.getByRole('button', { name: /自动识别/ }).click();
  await expect(page.getByText('87')).toBeVisible();
  await expect(page.getByRole('link', { name: /海边/ })).toContainText('DAG 孵化');
  await page.getByRole('button', { name: /全部标签/ }).click();
  await page.getByLabel('搜索标签').fill('假期');
  await expect(page.getByText('山林', { exact: true })).toHaveCount(0);
  await expect(page.getByText('海边', { exact: true })).toBeVisible();
  await page.getByLabel('搜索标签').fill('旅行/广东');
  await details.click();
  await page.getByRole('button', { name: '编辑 旅行/广东/海边' }).click();
  await expect(page.getByRole('dialog')).toBeVisible();
});

test('同名标签显示父路径，分类筛选按完整路径段匹配', async ({ page, context, data, api }) => {
  api.on({ getForkLocalizedNames: () => ({ json: [] }) });
  const time = '2026-12-01T00:00:00Z';
  data.addTags(
    ['旅行/海边', '旅行记录/海边'].map((value, index) => ({
      id: String(index),
      value,
      name: '海边',
      createdAt: time,
      updatedAt: time,
    })),
  );
  await context.route('**/api/fork/search-presets/catalog', (r) => r.fulfill({ json: { folders: [], presets: [] } }));
  await context.route('**/api/fork/tags/usage', (r) => r.fulfill({ json: [] }));
  await context.route('**/api/fork/tag-rules', (r) => r.fulfill({ json: [] }));
  await page.goto(Route.tags());
  const links = page.getByRole('link', { name: /海边/ });
  await expect(links).toHaveCount(2);
  await expect(links.filter({ hasText: '旅行记录' })).toHaveCount(1);
  await page.getByLabel('标签分类').selectOption('旅行');
  await expect(links).toHaveCount(1);
  await expect(links).toHaveAttribute('href', Route.tags({ path: '旅行/海边' }));
});
