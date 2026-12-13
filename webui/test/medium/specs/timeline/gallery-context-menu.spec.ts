import { Route } from '#lib/route.ts';
import { factory } from '#test/common/factories.ts';
import { expect, test } from '#test/medium/fixtures.ts';
import { AssetVisibility, SharedLinkType } from '@immich/sdk';

/** 单独验证鼠标和键盘选择，不让场景叠放和地名服务影响命中资产。 */
test.beforeEach(async ({ page, api }) => {
  api.on({ getForkLocalizedNames: () => ({ json: [] }) });
  await page.addInitScript(() => {
    if (location.protocol.startsWith('http')) localStorage.setItem('immich.scene-stacks', 'false');
  });
});

/** 随机图库单张右键复用首页动作，右键本身不勾选、不批量收藏其他照片。 */
test('random gallery opens the existing single asset menu', async ({ page, data, api, app }) => {
  const first = factory.asset({ ownerId: data.user.id });
  const second = factory.asset({ ownerId: data.user.id });
  data.addAssets([first, second]);
  api.on({ searchRandom: () => ({ json: [first, second] }) });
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
  await app.timeline.thumbnail(first).click({ button: 'right', delay: 450 });
  const menu = page.getByRole('menu', { name: 'actions', exact: true });
  await expect(menu.getByRole('menuitem', { name: 'download', exact: true })).toBeVisible();
  await expect(menu.getByRole('menuitem', { name: 'set_as_album_cover', exact: true })).toHaveCount(0);
  await expect(app.timeline.thumbnail(first)).not.toHaveAttribute('data-selected');
  await menu.getByRole('menuitem', { name: 'to_favorite', exact: true }).click();
  expect(api.updateAsset).toHaveBeenCalledWith({ params: { id: first.id }, body: { isFavorite: true } });
  expect(api.updateAssets.calls).toHaveLength(0);
});

for (const modifier of ['Control', 'Meta'] as const) {
  /** 修饰键点选两张后，带修饰键右键只对已选集合批量操作，不新开标签或触发长按选择。 */
  test(`${modifier} multi selection supports bulk right click in the random gallery`, async ({
    page,
    context,
    data,
    api,
    app,
  }) => {
    const first = factory.asset({ ownerId: data.user.id });
    const second = factory.asset({ ownerId: data.user.id });
    const third = factory.asset({ ownerId: data.user.id });
    data.addAssets([first, second, third]);
    api.on({ searchRandom: () => ({ json: [first, second, third] }) });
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
    await app.timeline.thumbnail(first).click({ modifiers: [modifier] });
    await app.timeline.thumbnail(second).click({ modifiers: [modifier] });
    await expect(app.timeline.thumbnail(first)).toHaveAttribute('data-selected', 'true');
    await expect(app.timeline.thumbnail(second)).toHaveAttribute('data-selected', 'true');
    await app.timeline.thumbnail(second).click({ button: 'right', modifiers: [modifier, 'Shift'], delay: 450 });
    const menu = page.getByRole('menu', { name: 'actions', exact: true });
    await expect(menu.getByRole('menuitem', { name: 'set_as_album_cover', exact: true })).toHaveCount(0);
    await menu.getByRole('menuitem', { name: 'to_favorite', exact: true }).click();
    expect(api.updateAssets).toHaveBeenCalledWith({ body: { ids: [first.id, second.id], isFavorite: true } });
    expect(api.updateAsset.calls).toHaveLength(0);
    expect(context.pages()).toHaveLength(1);
    await expect(app.timeline.thumbnail(third)).not.toHaveAttribute('data-selected');
  });
}

/** 随机页Shift连续选取三张，再右键中间一张，提交完整区间而非单张或悬停候选。 */
test('shift range selection targets the whole selected range', async ({ page, data, api, app }) => {
  const assets = Array.from({ length: 4 }, () => factory.asset({ ownerId: data.user.id, width: 800, height: 600 }));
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
  await app.timeline.thumbnail(assets[0]).click({ modifiers: ['Control'] });
  await app.timeline.thumbnail(assets[2]).click({ modifiers: ['Shift'] });
  for (const asset of assets.slice(0, 3))
    await expect(app.timeline.thumbnail(asset)).toHaveAttribute('data-selected', 'true');
  await app.timeline.thumbnail(assets[1]).click({ button: 'right' });
  await page
    .getByRole('menu', { name: 'actions', exact: true })
    .getByRole('menuitem', { name: 'to_favorite', exact: true })
    .click();
  expect(api.updateAssets).toHaveBeenCalledWith({
    body: { ids: expect.arrayContaining(assets.slice(0, 3).map((asset) => asset.id)), isFavorite: true },
  });
  expect(api.updateAssets.calls[0].body.ids).toHaveLength(3);
  await expect(app.timeline.thumbnail(assets[3])).not.toHaveAttribute('data-selected');
});

/** 多选其他照片时右键未选中照片仍走单张动作，既有选择不被清空或扩展。 */
test('right clicking an unselected asset retains the selection and acts on that asset only', async ({
  page,
  data,
  api,
  app,
}) => {
  const assets = Array.from({ length: 3 }, () => factory.asset({ ownerId: data.user.id }));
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
  await app.timeline.thumbnail(assets[0]).click({ modifiers: ['Control'] });
  await app.timeline.thumbnail(assets[1]).click({ modifiers: ['Control'] });
  await app.timeline.thumbnail(assets[2]).click({ button: 'right' });
  await page
    .getByRole('menu', { name: 'actions', exact: true })
    .getByRole('menuitem', { name: 'to_favorite', exact: true })
    .click();
  expect(api.updateAsset).toHaveBeenCalledWith({ params: { id: assets[2].id }, body: { isFavorite: true } });
  expect(api.updateAssets.calls).toHaveLength(0);
  for (const asset of assets.slice(0, 2))
    await expect(app.timeline.thumbnail(asset)).toHaveAttribute('data-selected', 'true');
  await expect(app.timeline.thumbnail(assets[2])).not.toHaveAttribute('data-selected');
});

/** 首页时间线也支持相同的Ctrl选择和批量右键，不只修复随机图库。 */
test('main timeline shares the bulk context menu', async ({ page, data, api, app }) => {
  const assets = Array.from({ length: 2 }, () => factory.asset({ ownerId: data.user.id }));
  data.addAssets(assets);
  await page.goto(Route.photos());
  for (const asset of assets) await app.timeline.thumbnail(asset).click({ modifiers: ['Control'] });
  await app.timeline.thumbnail(assets[0]).click({ button: 'right' });
  await page
    .getByRole('menu', { name: 'actions', exact: true })
    .getByRole('menuitem', { name: 'to_favorite', exact: true })
    .click();
  expect(api.updateAssets).toHaveBeenCalledWith({ body: { ids: assets.map((asset) => asset.id), isFavorite: true } });
});

/** 合并选择含他人照片时，只保留读取和分享类操作，不提供仅所有者能执行的批量修改。 */
test('mixed ownership selections do not expose owner-only bulk actions', async ({ page, data, api, app }) => {
  const own = factory.asset({ ownerId: data.user.id });
  const other = factory.asset({ ownerId: factory.user().id });
  data.addAssets([own, other]);
  api.on({ searchRandom: () => ({ json: [own, other] }) });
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
  for (const asset of [own, other]) await app.timeline.thumbnail(asset).click({ modifiers: ['Control'] });
  await app.timeline.thumbnail(own).click({ button: 'right' });
  const menu = page.getByRole('menu', { name: 'actions', exact: true });
  await expect(menu.getByRole('menuitem', { name: 'download', exact: true })).toBeVisible();
  for (const name of ['to_favorite', 'to_archive', 'tag', 'set_as_album_cover']) {
    await expect(menu.getByRole('menuitem', { name, exact: true })).toHaveCount(0);
  }
  await page.keyboard.press('Escape');
  expect(api.updateAssets.calls).toHaveLength(0);
});

/** 分享链接复用图库，但不开放私有管理菜单或把Ctrl点击改为管理选择。 */
test('individual shared links retain their restricted viewer', async ({ page, data, app, context }) => {
  const asset = factory.asset();
  data.addAssets(asset);
  const link = factory.sharedLink({ type: SharedLinkType.Individual, assets: [asset, factory.asset()] });
  data.addSharedLinks(link);
  await context.clearCookies();
  await page.goto(Route.viewSharedLink({ key: link.key }));
  await app.timeline.thumbnail(asset).click({ button: 'right' });
  await expect(page.getByRole('menu', { name: 'actions', exact: true })).toHaveCount(0);
});

for (const route of [Route.favorites(), Route.archive(), Route.recentlyAdded()]) {
  /** 其他普通时间线入口直接复用同一菜单，不逐页复制动作逻辑。 */
  test(`private timeline ${route} reuses the single asset menu`, async ({ page, data, api, app }) => {
    const asset = factory.asset({
      ownerId: data.user.id,
      isFavorite: true,
      visibility: route === Route.archive() ? AssetVisibility.Archive : AssetVisibility.Timeline,
    });
    data.addAssets(asset);
    await page.goto(route);
    await app.timeline.thumbnail(asset).click({ button: 'right' });
    await page
      .getByRole('menu', { name: 'actions', exact: true })
      .getByRole('menuitem', { name: 'unfavorite', exact: true })
      .click();
    expect(api.updateAsset).toHaveBeenCalledWith({ params: { id: asset.id }, body: { isFavorite: false } });
  });
}

/** 批量归档复用已有写接口，精确提交选中集合，不包含随机页其他照片。 */
test('bulk archive targets selected random assets', async ({ page, data, api, app }) => {
  const assets = Array.from({ length: 3 }, () => factory.asset({ ownerId: data.user.id }));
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
  for (const asset of assets.slice(0, 2)) await app.timeline.thumbnail(asset).click({ modifiers: ['Control'] });
  await app.timeline.thumbnail(assets[0]).click({ button: 'right' });
  await page
    .getByRole('menu', { name: 'actions', exact: true })
    .getByRole('menuitem', { name: 'to_archive', exact: true })
    .click();
  expect(api.updateAssets).toHaveBeenCalledWith({
    body: { ids: assets.slice(0, 2).map((a) => a.id), visibility: AssetVisibility.Archive },
  });
});
