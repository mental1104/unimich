import { Route } from '#lib/route.ts';
import { expect, test } from '#test/medium/fixtures.ts';

test('按需发现仅展示候选并说明去重范围', async ({ page, context, api, data }) => {
  api.on({ getForkLocalizedNames: () => ({ json: [] }) });
  const time = '2026-01-01T00:00:00Z';
  data.addTags([{ id: '1', value: '旅行', name: '旅行', createdAt: time, updatedAt: time }]);
  for (const path of ['tags/usage', 'tag-rules'])
    await context.route('**/api/fork/' + path, (r) => r.fulfill({ json: [] }));
  const calls: string[] = [];
  page.on('request', (r) => {
    if (r.method() !== 'GET' && /\/api\/(tags|fork\/(tags|search-presets|tag-rules))/.test(r.url()))
      calls.push(new URL(r.url()).pathname);
  });
  await context.route('**/api/fork/tags/discover', (r) =>
    r.fulfill({
      json: {
        dagNode: 'enrichment.discovery',
        model: 'clip',
        scanned: 100,
        duplicates: 2,
        unchecked: 1,
        candidates: [{ name: '海边 · 日落', samples: [], days: 6, similarity: 80 }],
      },
    }),
  );
  await page.goto(Route.tags());
  await page.getByRole('button', { name: 'DAG 发现' }).click();
  expect(calls).toEqual([]);
  await page.getByRole('button', { name: '开始发现' }).click();
  await expect(page.getByRole('heading', { name: '海边 · 日落' })).toBeVisible();
  await expect(page.getByText('DAG 孵化', { exact: true })).toBeVisible();
  await expect(page.getByText(/仅核对了名称/)).toBeVisible();
  expect(calls).toEqual(['/api/fork/tags/discover']);
});
