import { Route } from '#lib/route.ts';
import { factory } from '#test/common/factories.ts';
import { expect, test } from '#test/medium/fixtures.ts';

/** 保持评分展示偏好关闭，验证右键编辑入口不依赖信息面板的显示开关。 */
test.beforeEach(async ({ page, api }) => {
  api.on({ getForkLocalizedNames: () => ({ json: [] }) });
  await page.addInitScript(() => {
    if (location.protocol.startsWith('http')) localStorage.setItem('immich.scene-stacks', 'false');
  });
});

for (const rating of [1, 2, 3, 4, 5]) {
  /** 单张评分必须由鼠标明确点选，不能仅展示快捷键提示或更改其他已选照片。 */
  test(`single photo context menu saves ${rating} stars with rating display disabled`, async ({
    page,
    data,
    api,
    app,
  }) => {
    const assets = Array.from({ length: 2 }, () => factory.asset({ ownerId: data.user.id }));
    data.addAssets(assets);
    await page.goto(Route.photos());
    await app.timeline.thumbnail(assets[1]).click({ modifiers: ['ControlOrMeta'] });
    await app.timeline.thumbnail(assets[0]).click({ button: 'right' });
    const menu = page.getByRole('menu', { name: 'actions', exact: true });
    await expect(menu.getByRole('menuitem', { name: 'to_favorite', exact: true })).toBeVisible();
    await menu.getByRole('menuitem', { name: 'rate_asset', exact: true }).hover();
    const options = page.getByRole('menu', { name: 'rate_asset', exact: true }).getByRole('menuitem');
    await expect(options).toHaveCount(6);
    expect(api.updateAsset.calls).toHaveLength(0);
    expect(api.updateAssets.calls).toHaveLength(0);
    await options.nth(5 - (rating ?? 0)).click();
    expect(api.updateAsset).toHaveBeenCalledWith({ params: { id: assets[0].id }, body: { rating } });
    expect(api.updateAssets.calls).toHaveLength(0);
    await expect(menu).toHaveCount(0);
    await expect(app.timeline.thumbnail(assets[1])).toHaveAttribute('data-selected', 'true');
  });
}

for (const rating of [4, null]) {
  /** 随机页批量评分/清除只提交两张选中照片，并保留第三张和喜欢状态。 */
  test(`random bulk rating saves ${rating} to the selected photos only`, async ({ page, data, api, app }) => {
    const assets = Array.from({ length: 3 }, () => factory.asset({ ownerId: data.user.id, isFavorite: true }));
    data.addAssets(assets);
    api.on({ searchRandom: () => ({ json: assets }) });
    await page.goto(Route.randomPhotos());
    expect(api.searchRandom).toHaveBeenCalledWith({
      body: {
        type: 'IMAGE',
        visibility: 'timeline',
        size: 60,
        withDeleted: false,
        forkShuffle: { seed: expect.any(Number) },
      },
    });
    for (const asset of assets.slice(0, 2)) await app.timeline.thumbnail(asset).click({ modifiers: ['ControlOrMeta'] });
    await app.timeline.thumbnail(assets[0]).click({ button: 'right' });
    const menu = page.getByRole('menu', { name: 'actions', exact: true });
    await expect(menu.getByRole('menuitem', { name: 'unfavorite', exact: true })).toBeVisible();
    await menu.getByRole('menuitem', { name: 'rate_asset', exact: true }).hover();
    const options = page.getByRole('menu', { name: 'rate_asset', exact: true }).getByRole('menuitem');
    await expect(options).toHaveCount(6);
    expect(api.updateAsset.calls).toHaveLength(0);
    expect(api.updateAssets.calls).toHaveLength(0);
    await options.nth(5 - (rating ?? 0)).click();
    expect(api.updateAssets).toHaveBeenCalledWith({
      body: { ids: assets.slice(0, 2).map((asset) => asset.id), rating },
    });
    expect(api.updateAsset.calls).toHaveLength(0);
    await expect(app.timeline.thumbnail(assets[2])).not.toHaveAttribute('data-selected');
  });
}

/** 移出评分菜单不发送写请求，单张当前评分可明确清除为null。 */
test('leaving the submenu is read only and clearing a current rating saves null', async ({ page, data, api, app }) => {
  const asset = factory.asset({ ownerId: data.user.id, exifInfo: { rating: 3 }, isFavorite: true });
  data.addAssets(asset);
  await page.goto(Route.photos());
  await app.timeline.thumbnail(asset).click({ button: 'right' });
  const menu = page.getByRole('menu', { name: 'actions', exact: true });
  await expect(menu.getByRole('menuitem', { name: 'unfavorite', exact: true })).toBeVisible();
  const trigger = menu.getByRole('menuitem', { name: 'rate_asset', exact: true });
  await trigger.hover();
  const options = page.getByRole('menu', { name: 'rate_asset', exact: true }).getByRole('menuitem');
  await expect(options).toHaveCount(6);
  expect((await options.first().boundingBox())!.x).toBeGreaterThan((await trigger.boundingBox())!.x);
  await menu.getByRole('menuitem', { name: 'unfavorite', exact: true }).hover();
  await expect(options).toHaveCount(0);
  expect(api.updateAsset.calls).toHaveLength(0);
  await trigger.hover();
  await options.last().click();
  expect(api.updateAsset).toHaveBeenCalledWith({ params: { id: asset.id }, body: { rating: null } });
});

/** 他人照片以及混合归属的多选集合不开放评分或喜欢写入，沿用服务端所有权边界。 */
test('other owners and mixed ownership cannot rate or favorite from the context menu', async ({
  page,
  data,
  api,
  app,
}) => {
  const assets = [factory.asset({ ownerId: data.user.id }), factory.asset({ ownerId: factory.user().id })];
  data.addAssets(assets);
  api.on({ searchRandom: () => ({ json: assets }) });
  await page.goto(Route.randomPhotos());
  expect(api.searchRandom).toHaveBeenCalledWith({
    body: {
      type: 'IMAGE',
      visibility: 'timeline',
      size: 60,
      withDeleted: false,
      forkShuffle: { seed: expect.any(Number) },
    },
  });
  await app.timeline.thumbnail(assets[1]).click({ button: 'right' });
  const menu = page.getByRole('menu', { name: 'actions', exact: true });
  for (const name of ['rate_asset', 'to_favorite', 'unfavorite', 'add_tag'])
    await expect(menu.getByRole('menuitem', { name, exact: true })).toHaveCount(0);
  await page.keyboard.press('Escape');
  for (const asset of assets) await app.timeline.thumbnail(asset).click({ modifiers: ['ControlOrMeta'] });
  await app.timeline.thumbnail(assets[0]).click({ button: 'right' });
  for (const name of ['rate_asset', 'to_favorite', 'unfavorite', 'add_tag'])
    await expect(menu.getByRole('menuitem', { name, exact: true })).toHaveCount(0);
  await page.keyboard.press('Escape');
  expect(api.updateAsset.calls).toHaveLength(0);
  expect(api.updateAssets.calls).toHaveLength(0);
});

for (const bulk of [false, true]) {
  /** 标签展示关闭时仍能从右键选择既有标签；单张与批量请求必须使用准确目标集合。 */
  test(`context menu adds an existing tag with display disabled, bulk=${bulk}`, async ({ page, data, api, app }) => {
    const assets = Array.from({ length: 3 }, () => factory.asset({ ownerId: data.user.id }));
    const tag = factory.tag({ name: 'Travel' });
    data.addAssets(assets).addTags(tag);
    api.on({ bulkTagAssets: () => ({ json: { count: bulk ? 2 : 1 } }) });
    await page.goto(Route.photos());
    if (bulk)
      for (const asset of assets.slice(0, 2))
        await app.timeline.thumbnail(asset).click({ modifiers: ['ControlOrMeta'] });
    await app.timeline.thumbnail(assets[0]).click({ button: 'right' });
    await page
      .getByRole('menu', { name: 'actions', exact: true })
      .getByRole('menuitem', { name: 'add_tag', exact: true })
      .click();
    const dialog = page.getByRole('dialog').filter({ has: page.getByText('tag_assets', { exact: true }).first() });
    const submit = dialog.getByRole('button', { name: 'tag_assets', exact: true });
    await expect(submit).toBeDisabled();
    await dialog.getByRole('combobox').fill('Travel');
    await dialog.getByRole('option', { name: 'Travel', exact: true }).click();
    await submit.click();
    expect(api.bulkTagAssets).toHaveBeenCalledWith({
      body: { assetIds: assets.slice(0, bulk ? 2 : 1).map((asset) => asset.id), tagIds: [tag.id] },
    });
    expect(api.upsertTags.calls).toHaveLength(0);
    await expect(dialog).toHaveCount(0);
  });
}

/** 右键可以新建并应用标签；创建标签与给照片打标签是两个明确、分别验证的请求。 */
test('context menu creates a new tag and applies it to a single photo', async ({ page, data, api, app }) => {
  const asset = factory.asset({ ownerId: data.user.id });
  const tag = factory.tag({ name: 'NewTrip' });
  data.addAssets(asset);
  api.on({ upsertTags: () => ({ json: [tag] }), bulkTagAssets: () => ({ json: { count: 1 } }) });
  await page.goto(Route.photos());
  await app.timeline.thumbnail(asset).click({ button: 'right' });
  await page
    .getByRole('menu', { name: 'actions', exact: true })
    .getByRole('menuitem', { name: 'add_tag', exact: true })
    .click();
  const dialog = page.getByRole('dialog').filter({ has: page.getByText('tag_assets', { exact: true }).first() });
  await dialog.getByRole('combobox').fill('NewTrip');
  await dialog.getByRole('option', { name: 'NewTrip', exact: true }).click();
  await dialog.getByRole('button', { name: 'tag_assets', exact: true }).click();
  expect(api.upsertTags).toHaveBeenCalledWith({ body: { tags: ['NewTrip'] } });
  expect(api.bulkTagAssets).toHaveBeenCalledWith({ body: { assetIds: [asset.id], tagIds: [tag.id] } });
});

test('rating submenu stays on screen at the right edge and Escape leaves the photo unchanged', async ({
  page,
  app,
  data,
  api,
}) => {
  const asset = factory.asset({ ownerId: data.user.id });
  data.addAssets(asset);
  await page.goto(Route.photos());
  await app.timeline.thumbnail(asset).evaluate((node) => {
    node.dispatchEvent(
      new MouseEvent('contextmenu', { bubbles: true, button: 2, clientX: innerWidth - 8, clientY: 220 }),
    );
  });
  const trigger = page.getByRole('menuitem', { name: 'rate_asset', exact: true });
  await trigger.hover();
  const submenu = page.getByRole('menu', { name: 'rate_asset', exact: true });
  await expect(submenu).toBeInViewport({ ratio: 1 });
  expect((await submenu.boundingBox())!.x).toBeLessThan((await trigger.boundingBox())!.x);
  await page.keyboard.press('Escape');
  await expect(submenu).toHaveCount(0);
  expect(api.updateAsset.calls).toHaveLength(0);
});

for (const bulk of [false, true]) {
  test(`clicking the rating row repeats the last saved stars after reload (bulk=${bulk})`, async ({
    page,
    data,
    api,
    app,
  }) => {
    const assets = Array.from({ length: 3 }, () =>
      factory.asset({ ownerId: data.user.id, localDateTime: '2025-01-01T12:00:00.000Z', width: 360, height: 360 }),
    );
    data.addAssets(assets);
    await page.goto(Route.photos());
    const trigger = page.getByRole('menuitem', { name: 'rate_asset', exact: true });
    await app.timeline.thumbnail(assets[0]).click({ button: 'right' });
    await trigger.click();
    const options = page.getByRole('menu', { name: 'rate_asset', exact: true }).getByRole('menuitem');
    await expect(options).toHaveCount(6);
    expect(api.updateAsset.calls).toHaveLength(0);
    await options.nth(1).click();
    expect(api.updateAsset).toHaveBeenCalledWith({ params: { id: assets[0].id }, body: { rating: 4 } });
    await expect
      .poll(() => page.evaluate((id) => localStorage.getItem('immich.last-rating.' + id), data.user.id))
      .toBe('4');
    await page.reload();
    if (bulk) {
      for (const asset of assets.slice(1)) await app.timeline.thumbnail(asset).click({ modifiers: ['ControlOrMeta'] });
    }
    await app.timeline.thumbnail(assets[1]).click({ button: 'right' });
    await expect(trigger).toContainText('4');
    if (bulk) {
      await trigger.hover();
      await expect(options).toHaveCount(6);
    }
    await trigger.click();
    await expect(trigger).toHaveCount(0);
    if (bulk) {
      expect(api.updateAssets).toHaveBeenCalledWith({
        body: { ids: assets.slice(1).map((asset) => asset.id), rating: 4 },
      });
    } else {
      expect(api.updateAsset).toHaveBeenCalledWith({ params: { id: assets[1].id }, body: { rating: 4 } });
    }
  });
}

test('clearing a rating preserves the last star shortcut', async ({ page, data, api, app }) => {
  const asset = factory.asset({ ownerId: data.user.id, exifInfo: { rating: 2 } });
  data.addAssets(asset);
  await page.goto(Route.photos());
  await page.evaluate((id) => localStorage.setItem('immich.last-rating.' + id, '5'), data.user.id);
  const trigger = page.getByRole('menuitem', { name: 'rate_asset', exact: true });
  await app.timeline.thumbnail(asset).click({ button: 'right' });
  await trigger.hover();
  await page.getByRole('menu', { name: 'rate_asset', exact: true }).getByRole('menuitem').last().click();
  expect(api.updateAsset).toHaveBeenCalledWith({ params: { id: asset.id }, body: { rating: null } });
  await app.timeline.thumbnail(asset).click({ button: 'right' });
  await expect(trigger).toContainText('5');
});
