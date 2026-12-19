import { Route } from '#lib/route.ts';
import { factory } from '#test/common/factories.ts';
import { expect, test } from '#test/medium/fixtures.ts';

test('stack strip lists the stack and the detail panel follows the selected asset', async ({
  page,
  data,
  app,
  api,
}) => {
  api.on({ getForkLocalizedNames: () => ({ json: [] }) });
  await page.route('**/api/assets/*/metadata', (r) => r.fulfill({ json: [] }));
  await page.route('**/api/fork/scene-stacks/query', (route) => route.fulfill({ json: { groups: [] } }));
  await page.route('**/api/fork/photo-versions/query', (route) => route.fulfill({ json: [] }));
  const primary = factory.asset({ tags: [factory.tag({ name: '1', value: 'test/1' })] });
  const second = factory.asset({ tags: [factory.tag({ name: '2', value: 'test/2' })] });
  data
    .addStacks(factory.stack({ assets: [primary, second] }))
    .setPreferences(factory.preferences({ tags: { enabled: true, sidebarWeb: false } }));
  await page.goto(Route.viewAsset({ id: primary.id }));
  await app.viewer.waitForAsset(primary);

  await expect(app.viewer.stack).toBeVisible();
  await expect(app.viewer.stackAssets).toHaveCount(2);

  await app.viewer.openDetailPanel();
  await expect(app.viewer.tags.first()).toHaveText('test/1');

  await app.viewer.stackThumbnail(second).click();
  await expect(app.viewer.tags.first()).toHaveText('test/2');
});

test('compares siblings and branch tips without attaching unrecorded files', async ({ page, data, app, api }) => {
  const [root, warm, cold, retouch, unknown] = ['root', 'warm', 'cold', 'retouch', 'unknown'].map((originalFileName) =>
    factory.asset({ originalFileName }),
  );
  const stack = factory.stack({ assets: [root, warm, cold, retouch, unknown] });
  let stackReads = 0;
  data.addStacks(stack);
  api.on({ getForkLocalizedNames: () => ({ json: [] }) });
  await page.route('**/api/assets/*/metadata', (r) => r.fulfill({ json: [] }));
  await page.route('**/api/fork/scene-stacks/query', (r) => r.fulfill({ json: { groups: [] } }));
  await page.route('**/api/fork/photo-versions/query', (r) => r.fulfill({ json: [stack.id] }));
  await page.route('**/api/fork/photo-edit-advice', (r) =>
    r.fulfill({ json: { enabled: true, projects: [{ assetId: root.id }] } }),
  );
  await page.route('**/api/fork/photo-edit-advice/assets/' + root.id, (r) =>
    r.fulfill({
      json: {
        assetId: root.id,
        versions: [warm, cold, retouch].map((a) => ({
          id: a.id,
          createdAt: '2026-01-01',
          committedAt: '2026-01-02',
          note: a.originalFileName,
          parentId: a === retouch ? warm.id : null,
        })),
      },
    }),
  );
  await page.route('**/api/stacks/' + stack.id, (r) => {
    if (r.request().method() === 'GET') stackReads++;
    return r.request().method() === 'PUT'
      ? r.fulfill({ json: { ...stack, primaryAssetId: r.request().postDataJSON().primaryAssetId } })
      : r.fallback();
  });
  await page.goto(Route.viewAsset({ id: root.id }));
  await app.viewer.waitForAsset(root);
  await page.getByTestId('viewer-versions').click();
  const panel = page.getByTestId('version-panel');
  await expect(panel.getByText('version_picker.unlinked')).toHaveCount(1);
  // 查看器首次读取和打开版本树时的重新校验。焦点投影不应再读取堆叠。
  expect(stackReads).toBeLessThanOrEqual(2);
  await panel.getByTestId('branch-compare').first().click();
  const dialog = page.getByRole('dialog', { name: 'version_picker.picker' });
  await expect(dialog.getByRole('img')).toHaveCount(2);
  await expect(dialog.getByAltText('warm')).toBeVisible();
  await dialog.getByText('version_picker.tips').click();
  await expect(dialog.getByAltText('retouch')).toBeVisible();
  await expect(dialog.getByAltText('warm')).toHaveCount(0);
  await dialog.getByText('version_picker.slide').click();
  await expect(dialog.getByLabel('version_picker.split')).toBeVisible();
  await dialog.getByText('version_picker.grid', { exact: false }).click();
  await dialog.getByText('version_picker.reference').click();
  await expect(dialog.getByRole('img')).toHaveCount(3);
  await dialog.getByText('version_picker.set', { exact: true }).first().click();
  await expect(dialog.getByText('★ version_picker.primary')).toHaveCount(1);
  await dialog.getByRole('button', { name: 'close', exact: true }).click();
  await panel.getByRole('button', { name: /warm/ }).first().click();
  await expect(panel.getByRole('link', { name: /version_picker.edit/ })).toHaveAttribute(
    'href',
    '/photo-edit-advice?assetId=' + root.id + '&fromVersion=' + warm.id,
  );
});

test('can reach the fifth branch and compare a single parent edge', async ({ page, data, app, api }) => {
  const root = factory.asset({ originalFileName: 'root' });
  const children = Array.from({ length: 5 }, (_, i) => factory.asset({ originalFileName: 'child-' + i }));
  const stack = factory.stack({ assets: [root, ...children] });
  data.addStacks(stack);
  api.on({ getForkLocalizedNames: () => ({ json: [] }) });
  await page.route('**/api/assets/*/metadata', (r) => r.fulfill({ json: [] }));
  await page.route('**/api/fork/scene-stacks/query', (r) => r.fulfill({ json: { groups: [] } }));
  await page.route('**/api/fork/photo-versions/query', (r) => r.fulfill({ json: [stack.id] }));
  await page.route('**/api/fork/photo-edit-advice', (r) =>
    r.fulfill({ json: { enabled: true, projects: [{ assetId: root.id }] } }),
  );
  await page.route('**/api/fork/photo-edit-advice/assets/' + root.id, (r) =>
    r.fulfill({
      json: {
        assetId: root.id,
        versions: children.map((a) => ({
          id: a.id,
          createdAt: '2026-01-01',
          committedAt: '2026-01-02',
          note: a.originalFileName,
          parentId: null,
        })),
      },
    }),
  );
  await page.goto(Route.viewAsset({ id: root.id }));
  await app.viewer.waitForAsset(root);
  await page.getByTestId('open-versions').click();
  await page.getByTestId('branch-compare').click();
  const dialog = page.getByRole('dialog', { name: 'version_picker.picker' });
  await expect(dialog.getByRole('img')).toHaveCount(4);
  await dialog.getByRole('button', { name: 'next', exact: true }).click();
  await expect(dialog.getByAltText('child-4')).toBeVisible();
  await page.keyboard.press('Escape');
  await expect(dialog).not.toBeVisible();
  await page.getByTestId('version-panel').getByRole('button', { name: 'version_picker.path' }).first().click();
  await expect(dialog.getByAltText('root')).toBeVisible();
  await expect(dialog.getByAltText('child-0')).toBeVisible();
});

test('a single photo opens versions from the toolbar and details without AI actions', async ({
  page,
  data,
  app,
  api,
}) => {
  api.on({ getForkLocalizedNames: () => ({ json: [] }) });
  await page.route('**/api/assets/*/metadata', (r) => r.fulfill({ json: [] }));
  await page.route('**/api/fork/scene-stacks/query', (route) => route.fulfill({ json: { groups: [] } }));
  const asset = factory.asset();
  data.addAssets(asset);
  await page.goto(Route.viewAsset({ id: asset.id }));
  await app.viewer.waitForAsset(asset);
  await page.getByTestId('viewer-versions').click();
  await expect(page.getByTestId('version-current')).toContainText(asset.originalFileName);
  await expect(page.getByRole('button', { name: /photo_ai/ })).toHaveCount(0);
  await page.getByTestId('viewer-versions').click();
  await app.viewer.openDetailPanel();
  const child = factory.asset({ originalFileName: 'new-crop.jpg' });
  const freshStack = factory.stack({ assets: [asset, child] });
  await page.route('**/api/assets/' + asset.id, (r) =>
    r.fulfill({ json: { ...asset, stack: { id: freshStack.id, primaryAssetId: asset.id, assetCount: 2 } } }),
  );
  await page.route('**/api/stacks/' + freshStack.id, (r) => r.fulfill({ json: freshStack }));
  await page.route('**/api/fork/photo-versions/query', (r) => r.fulfill({ json: [freshStack.id] }));
  await page.route('**/api/fork/photo-edit-advice', (r) => r.fulfill({ json: { enabled: true, projects: [] } }));
  await page.getByTestId('versions-tab').click();
  await expect(page.getByTestId('version-panel').getByTitle(child.originalFileName, { exact: true })).toBeVisible();
});

for (const rootRemoval of [true, false]) {
  test(
    'detaching ' + (rootRemoval ? 'the cover' : 'a branch') + ' keeps descendants after reopening',
    async ({ page, data, app, api, logger }) => {
      const [root, branch, left, right, leaf] = ['base', 'branch', 'left', 'right', 'leaf'].map((originalFileName) =>
        factory.asset({ originalFileName }),
      );
      const stack = factory.stack({ assets: [root, branch, left, right, leaf] });
      data.addStacks(stack);
      api.on({ getForkLocalizedNames: () => ({ json: [] }) });
      await page.route('**/api/fork/scene-stacks/query', (r) => r.fulfill({ json: { groups: [] } }));
      await page.route('**/api/fork/photo-versions/query', (r) => r.fulfill({ json: [stack.id] }));
      await page.route('**/api/fork/photo-edit-advice', (r) =>
        r.fulfill({ json: { enabled: true, projects: [{ assetId: root.id }] } }),
      );
      await page.route('**/api/fork/photo-edit-advice/assets/' + root.id, (r) =>
        r.fulfill({
          json: {
            assetId: root.id,
            versions: [branch, left, right, leaf].map((a) => ({
              id: a.id,
              createdAt: '2026-01-01',
              committedAt: '2026-01-02',
              note: a.originalFileName,
              parentId: a === branch ? null : a === leaf ? left.id : branch.id,
            })),
          },
        }),
      );
      const metadata = new Map();
      await page.route('**/api/assets/*/metadata', (r) =>
        r.fulfill({ json: metadata.get(r.request().url().split('/').at(-2)) ?? [] }),
      );
      await page.route('**/api/assets/metadata', (r) => {
        const { items } = r.request().postDataJSON();
        for (const item of items) metadata.set(item.assetId, [item]);
        return r.fulfill({ json: items });
      });
      let rejectFirst = rootRemoval;
      const target = rootRemoval ? root : branch;
      await page.route('**/api/stacks/' + stack.id, (r) => {
        if (r.request().method() === 'PUT') stack.primaryAssetId = r.request().postDataJSON().primaryAssetId;
        return r.fulfill({ json: stack });
      });
      await page.route('**/api/stacks/' + stack.id + '/assets/' + target.id, (r) => {
        expect(r.request().method()).toBe('DELETE');
        expect(stack.primaryAssetId).not.toBe(target.id);
        if (rejectFirst) {
          rejectFirst = false;
          return r.fulfill({ status: 409, json: { message: 'conflict' } });
        }
        stack.assets = stack.assets.filter((a) => a.id !== target.id);
        data.addStacks(stack);
        return r.fulfill({ status: 204 });
      });
      await page.goto(Route.viewAsset({ id: root.id }));
      await app.viewer.waitForAsset(root);
      await page.getByTestId('viewer-versions').click();
      const panel = page.getByTestId('version-panel');
      if (!rootRemoval) await panel.getByTitle('branch', { exact: true }).click();
      await panel.getByTestId('detach-version').click();
      await expect(panel.getByTestId('confirm-detach')).toBeVisible();
      expect(stack.assets).toHaveLength(5);
      await panel.getByTestId('confirm-detach').click();
      if (rootRemoval) {
        await expect(panel.getByText('version_picker.removeFailed')).toBeVisible();
        expect(logger.error).toHaveBeenCalledWith(/409/);
        expect(stack.primaryAssetId).toBe(root.id);
        expect(stack.assets).toHaveLength(5);
        await panel.getByTestId('detach-version').click();
        await panel.getByTestId('confirm-detach').click();
      }
      await expect(panel.locator('li button[aria-pressed][title]')).toHaveCount(4);
      await page.getByTestId('viewer-versions').click();
      await expect(app.viewer.stackAssets).toHaveCount(4);
      await page.goto(Route.viewAsset({ id: stack.primaryAssetId }));
      await page.reload();
      await page.getByTestId('viewer-versions').click();
      const parent = panel
        .getByTitle(rootRemoval ? 'branch' : 'base', { exact: true })
        .locator('xpath=ancestor::li[1]');
      await expect(parent.getByTitle('left', { exact: true })).toBeVisible();
      await expect(parent.getByTitle('right', { exact: true })).toBeVisible();
      await expect(
        panel.getByTitle('left', { exact: true }).locator('xpath=ancestor::li[1]').getByTitle('leaf', { exact: true }),
      ).toBeVisible();
      await expect(panel.getByTitle(target.originalFileName, { exact: true })).toHaveCount(0);
    },
  );
}

for (const random of [true, false]) {
  test(
    'switch versions back to original in ' + (random ? 'random gallery' : 'timeline'),
    async ({ page, data, api, app }) => {
      const root = factory.asset({ originalFileName: 'root.jpg', width: 1200, height: 800 });
      const child = factory.asset({ originalFileName: 'crop.jpg', width: 400, height: 400 });
      const stack = factory.stack({ assets: [root, child] });
      data.addStacks(stack);
      api.on({ getForkLocalizedNames: () => ({ json: [] }) });
      await page.route('**/api/stacks/' + stack.id, (r) =>
        r.fulfill({ json: { ...stack, assets: stack.assets.map((a) => ({ ...a, stack: undefined })) } }),
      );
      await page.route('**/api/fork/scene-stacks/query', (r) => r.fulfill({ json: { groups: [] } }));
      await page.route('**/api/assets/*/metadata', (r) => r.fulfill({ json: [] }));
      await page.route('**/api/fork/photo-versions/query', (r) => r.fulfill({ json: [stack.id] }));
      await page.route('**/api/fork/photo-edit-advice', (r) => r.fulfill({ json: { enabled: true, projects: [] } }));
      if (random) {
        await page.route('**/api/search/random*', (r) => r.fulfill({ json: [root] }));
        await page.goto(Route.photos());
        await page.getByRole('combobox', { name: 'display_order' }).selectOption('random');
        await app.timeline.thumbnail(root).click();
      } else await page.goto(Route.viewAsset({ id: root.id }));
      await app.viewer.waitForAsset(root);
      await page.getByTestId('viewer-versions').click();
      await app.viewer.openDetailPanel();
      const panel = page.getByTestId('version-panel');
      for (const item of [child, root, child, root]) {
        const button = panel.getByTitle(item.originalFileName, { exact: true });
        await button.click();
        await expect(
          page.getByTestId('preview').locator('img').or(page.locator('img[data-testid="preview"]')).first(),
        ).toHaveAttribute('src', new RegExp(item.id), { timeout: 3000 });
        await expect(button).toHaveAttribute('aria-pressed', 'true');
        await expect(app.viewer.detailPanel.getByText(item.originalFileName, { exact: true })).toBeVisible();
      }
      const content = page.getByTestId('viewer-content');
      const width = await content.evaluate((e) => e.clientWidth);
      await page.getByTestId('capture-tab').click();
      await panel.getByTitle(child.originalFileName, { exact: true }).click();
      await expect(page.getByTestId('capture-tab')).toHaveAttribute('aria-pressed', 'true');
      await panel.getByRole('button', { name: 'close', exact: true }).click();
      await expect(panel).toHaveCount(0);
      await expect.poll(() => content.evaluate((e) => e.clientWidth)).toBeGreaterThan(width);
      await app.viewer.waitForAsset(child);
      if (!random) {
        await page.getByTestId('viewer-versions').click();
        await expect(page).toHaveURL(/photoVersion=/);
        await page.reload();
        await expect(panel.getByTitle(child.originalFileName, { exact: true })).toHaveAttribute('aria-pressed', 'true');
        await app.viewer.waitForAsset(child);
      }
    },
  );
}

test('switching to a newly committed version fits its decoded aspect before dimensions arrive', async ({
  page,
  data,
  app,
  api,
}) => {
  api.on({ getForkLocalizedNames: () => ({ json: [] }) });
  await page.route('**/api/assets/*/metadata', (r) => r.fulfill({ json: [] }));
  await page.route('**/api/fork/scene-stacks/query', (r) => r.fulfill({ json: { groups: [] } }));
  await page.route('**/api/fork/photo-versions/query', (r) => r.fulfill({ json: [] }));
  const original = factory.asset({ width: 400, height: 600 });
  const portrait = factory.asset({ width: 0, height: 0, thumbhash: null });
  const landscape = factory.asset({ width: 0, height: 0, thumbhash: null });
  data.addStacks(factory.stack({ assets: [original, portrait, landscape] }));
  await page.route('**/api/assets/*/thumbnail*', (route) => {
    const horizontal = route.request().url().includes(landscape.id);
    return route.fulfill({
      contentType: 'image/svg+xml',
      body: `<svg xmlns="http://www.w3.org/2000/svg" width="${horizontal ? 600 : 400}" height="${horizontal ? 400 : 600}"></svg>`,
    });
  });
  await page.goto(Route.viewAsset({ id: original.id }));
  await app.viewer.waitForAsset(original);
  const preview = page.getByTestId('preview');
  await expect(preview).toBeVisible();
  const initial = await preview.boundingBox();
  for (const asset of [portrait, landscape, portrait, original]) {
    await app.viewer.stackThumbnail(asset).click();
    await expect(preview).toHaveAttribute('src', new RegExp(asset.id));
    await expect
      .poll(async () => {
        const rect = await preview.boundingBox();
        return rect && rect.width / rect.height;
      })
      .toBeCloseTo(asset === landscape ? 1.5 : 2 / 3, 2);
    if (asset !== landscape) await expect.poll(() => preview.boundingBox()).toEqual(initial);
  }
});
