import { Route } from '#lib/route.ts';
import { expect, test } from '#test/medium/fixtures.ts';

test('富化规则预览与注册分离，切换历史范围后需要重新预览', async ({ page, context, data, api }, info) => {
  api.on({ getForkLocalizedNames: () => ({ json: [] }) });
  const time = '2026-12-01T00:00:00Z';
  data.addTags([{ id: '1', name: '山林', value: '山林', createdAt: time, updatedAt: time }]);
  await context.route('**/api/fork/search-presets/catalog', (r) =>
    r.fulfill({
      json: { folders: [], presets: [{ id: 'album', name: '所有照片', conditions: { mediaType: 'image' } }] },
    }),
  );
  for (const path of ['tags/usage', 'album-categories'])
    await context.route('**/api/fork/' + path, (r) =>
      r.fulfill({ json: path === 'album-categories' ? { categories: [], groups: [] } : [] }),
    );
  let saved = false,
    enabled = true;
  const rule = { name: '风景照片', tagId: '1', conditions: { mediaType: 'image' } };
  const preview = { revision: 'a'.repeat(64), count: 12, existing: 3, samples: [] };
  await context.route('**/api/fork/tag-rules/preview', (r) => {
    expect(r.request().postDataJSON()).toMatchObject(rule);
    return r.fulfill({ json: preview });
  });
  await context.route('**/api/fork/tag-rules', (r) => {
    if (r.request().method() === 'GET')
      return r.fulfill({ json: saved ? [{ ...rule, enabled, history: true, id: 'r', matches: 12, failures: 0 }] : [] });
    expect(r.request().postDataJSON()).toMatchObject({ ...rule, history: true, preview: preview.revision });
    saved = true;
    return r.fulfill({ json: preview });
  });
  await context.route('**/api/fork/tag-rules/r/pause', (r) => {
    enabled = false;
    return r.fulfill({ status: 204 });
  });
  await page.goto(Route.tags());
  const click = (name: string) => page.getByRole('button', { name, exact: true }).click();
  await click('富化规则');
  await click('设置匹配条件');
  await page.getByRole('dialog').getByRole('textbox').first().fill(rule.name);
  await page.getByRole('dialog').locator('button[type=submit]').click();
  await click('使用条件');
  await expect(page.getByText(/与智能相簿「所有照片」条件相同/)).toBeVisible();
  await page.getByPlaceholder('搜索已有标签').fill('山林');
  await click('预览匹配');
  await expect(page.getByText(/覆盖了本次命中的 25%/)).toBeVisible();
  await expect(page.getByText(/当前匹配/)).toContainText('12');
  expect(saved).toBe(false);
  await page.getByLabel(/包含历史素材/).check();
  await expect(page.getByRole('button', { name: '注册并启用' })).toBeDisabled();
  await click('预览匹配');
  await expect(page.getByText(/注册后会核对历史素材/)).toBeVisible();
  await page.screenshot({ path: info.outputPath('preview.png') });
  await click('注册并启用');
  await click('暂停');
  await expect(page.getByText(/已暂停/)).toBeVisible();
});
