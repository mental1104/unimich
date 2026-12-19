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
  await page.getByText('新建规则', { exact: true }).click();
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
  await page.getByRole('button', { name: /风景照片/ }).click();
  await click('暂停');
  await expect(page.getByText(/已暂停/)).toBeVisible();
});

test('自动打标只接收新增，按前缀查找规则并单独复核缺少标签的命中', async ({ page, context, api, data }) => {
  api.on({ getForkLocalizedNames: () => ({ json: [] }) });
  const time = '2026-12-01T00:00:00Z';
  data.addTags([{ id: '1', name: '测试', value: '测试', createdAt: time, updatedAt: time }]);
  for (const path of ['tags/usage', 'album-categories', 'search-presets/catalog']) {
    await context.route('**/api/fork/' + path, (r) =>
      r.fulfill({ json: path === 'tags/usage' ? [] : { categories: [], groups: [], folders: [], presets: [] } }),
    );
  }
  await context.route('**/api/fork/tag-rules', (r) =>
    r.fulfill({
      json: [
        {
          id: 'r',
          tagId: '1',
          conditions: {
            anyOf: [
              { fileName: { operator: 'startsWith', values: ['01234_'] } },
              { directory: { path: '/mnt/synology-photos/02-游戏记录/Photo-Game/测试', recursive: true } },
            ],
          },
          name: '测试游戏',
          history: false,
          autoTag: true,
          exclusive: true,
          created: time,
          matches: 6,
          tagged: 5,
          enabled: true,
          failures: 0,
        },
      ],
    }),
  );
  await context.route('**/api/fork/tag-rules/r/matches**', (r) => r.fulfill({ json: [] }));
  await page.goto(Route.tags());
  await page.getByRole('button', { name: '富化规则', exact: true }).click();
  await page.getByText('新建规则', { exact: true }).click();
  await page.getByLabel(/包含历史素材/).check();
  await page.getByLabel('自动打标 · 仅新增').check();
  await expect(page.getByLabel(/包含历史素材/)).toHaveCount(0);
  await page.getByLabel('搜索规则').fill('abc');
  await expect(page.getByText('测试游戏')).toHaveCount(0);
  await page.getByLabel('搜索规则').fill('01234_');
  await expect(page.getByText('测试游戏')).toBeVisible();
  await page.getByLabel('规则状态').selectOption('review');
  await page.getByRole('button', { name: /测试游戏/ }).click();
  const win = page.getByLabel('使用 Windows Z 盘路径');
  await win.check();
  await expect(page.locator('code')).toContainText(String.raw`Z:\Photos\02-游戏记录\Photo-Game\测试`);
  await win.uncheck();
  await expect(page.locator('code')).toContainText('Photos/02-游戏记录/Photo-Game/测试');
  const req = page.waitForRequest('**/matches?after=&pending=true');
  await page.getByRole('button', { name: '查看待复核 · 1' }).click();
  await req;
});
