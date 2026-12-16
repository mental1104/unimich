import { Route } from '#lib/route.ts';
import { factory } from '#test/common/factories.ts';
import { expect, test } from '#test/medium/fixtures.ts';
import { AssetTypeEnum } from '@immich/sdk';

/** api 仅拦截隔离浏览器请求；地名不是本次导航验收的数据依赖。 */
test.beforeEach(async ({ api, context }) => {
  await context.route('**/api/fork/scene-stacks/query', (route) => route.fulfill({ json: { groups: [] } }));
  api.on({ getForkLocalizedNames: () => ({ json: [] }) });
});

/** 混合照片和视频输入，经过真实路由切换与刷新后仍保持各自的查询范围。 */
test('photos and videos remain separate across navigation and reload', async ({ page, data, api, app }) => {
  await page.setViewportSize({ width: 1440, height: 900 });
  const image = factory.asset({ type: AssetTypeEnum.Image });
  const video = factory.asset({ type: AssetTypeEnum.Video });
  data.addAssets([image, video]);
  await page.goto(Route.photos());
  await expect(app.timeline.thumbnail(image)).toBeVisible();
  await expect(app.timeline.thumbnail(video)).toHaveCount(0);
  await expect(app.memories.card()).toHaveCount(0);
  await page.getByRole('group', { name: 'media_type' }).getByRole('button', { name: 'videos', exact: true }).click();
  await expect(app.timeline.thumbnail(video)).toBeVisible();
  await expect(app.timeline.thumbnail(image)).toHaveCount(0);
  await page.getByRole('button', { name: 'only_favorites' }).click();
  await expect.poll(() => api.getTimeBuckets.calls.at(-1)?.params?.isFavorite).toBe(true);
  expect(api.getTimeBuckets.calls.at(-1)?.params?.withPartners).toBeUndefined();
  await page.getByRole('button', { name: 'only_favorites' }).click();
  await expect.poll(() => api.getTimeBuckets.calls.at(-1)?.params?.isFavorite).toBeUndefined();
  await page.reload();
  await expect(app.timeline.thumbnail(video)).toBeVisible();
  expect(api.getTimeBuckets).toHaveBeenCalledWith({
    params: expect.objectContaining({ assetType: AssetTypeEnum.Video }),
  });
});

/** 随机照片查看器使用本批前后导航；关闭和刷新保留可用入口，换批才替换照片。 */
test('random gallery keeps its batch through viewer navigation and supports shuffling', async ({
  page,
  data,
  api,
  app,
}) => {
  const first = factory.asset();
  const second = factory.asset();
  const replacement = factory.asset();
  data.addAssets([first, second, replacement]);
  let batch = [first, second];
  api.on({ searchRandom: () => ({ json: batch }) });
  await page.goto(Route.randomPhotos());
  /** id 为本批照片 UUID；返回可点击缩略图定位器。 */
  const thumbnail = (id: string) => page.locator(`[data-thumbnail-focus-container][data-asset="${id}"]`);
  await thumbnail(first.id).click();
  await app.viewer.waitForAsset(first);
  await app.viewer.nextButton.click();
  await app.viewer.waitForAsset(second);
  await app.viewer.backButton.click();
  await expect(thumbnail(second.id)).toBeVisible();
  expect(api.searchRandom.calls).toHaveLength(1);
  batch = [replacement];
  await page.getByRole('button', { name: 'shuffle_photos' }).click();
  await expect(thumbnail(replacement.id)).toBeVisible();
  await expect(thumbnail(first.id)).toHaveCount(0);
  await page.reload();
  await expect(thumbnail(replacement.id)).toBeVisible();
  expect(api.searchRandom).toHaveBeenCalledWith({ body: expect.objectContaining({ type: AssetTypeEnum.Image }) });
});

test('scene expansion and version navigation remain independent', async ({ page, api, data, app }) => {
  const cover = factory.asset({ originalFileName: 'frame.jpg' });
  const raw = factory.asset({ originalFileName: 'frame.NEF' });
  const second = factory.asset({ fileCreatedAt: cover.fileCreatedAt, localDateTime: cover.localDateTime });
  const stack = factory.stack({ assets: [cover, raw] });
  cover.stack = { id: stack.id, primaryAssetId: cover.id, assetCount: 2 };
  raw.stack = cover.stack;
  api.on({ getStack: () => ({ json: stack }) });
  // RAW 版本只出现在叠放内，单图详情仍可按 ID 读取。
  await page.route('**/api/assets/' + raw.id, (route) => route.fulfill({ json: raw }));
  data.addAssets([cover, second]);
  await page.route('**/api/fork/photo-versions/query', (route) => route.fulfill({ json: [stack.id] }));
  await page.route('**/api/fork/scene-stacks/query', (route) =>
    route.fulfill({ json: { groups: [{ id: 'scene', coverId: cover.id, members: [cover.id, second.id] }] } }),
  );
  await page.goto(Route.photos());
  const first = app.timeline.thumbnail(cover);
  await expect(first.getByText('scene_ui.versions')).toBeVisible();
  await expect(app.timeline.thumbnail(second)).toHaveCount(0);
  await first.getByRole('button', { name: 'expand_scene_stack' }).click();
  await expect(app.timeline.thumbnail(second)).toBeVisible();
  await first.getByRole('button', { name: 'collapse_scene_stack' }).click();
  await expect(app.timeline.thumbnail(second)).toHaveCount(0);
  await first.click();
  await app.viewer.waitForAsset(cover);
  const versions = page.getByTestId('stack-slideshow');
  await expect(versions).toContainText('scene_ui.version_title');
  await versions.locator('[data-asset="' + raw.id + '"]').click();
  await expect(versions).toContainText('frame.NEF');
});

test('photos persist all three sort options and keep filters across random batches', async ({
  page,
  api,
  data,
  app,
}) => {
  const one = factory.asset();
  const video = factory.asset({ type: AssetTypeEnum.Video, isFavorite: true });
  data.addAssets([one, video]);
  api.on({ searchRandom: () => ({ json: [one] }) });
  await page.goto(Route.photos());
  const sort = page.getByRole('combobox', { name: 'display_order' });
  await expect(sort).toHaveValue('latest');
  await expect(page.getByRole('link', { name: 'random_photos' })).toHaveCount(0);
  await sort.selectOption('oldest');
  await expect.poll(() => api.getTimeBuckets.calls.at(-1)?.params?.order).toBe('asc');
  await page.reload();
  await expect(sort).toHaveValue('oldest');
  await sort.selectOption('random');
  await expect.poll(() => api.searchRandom.calls.length).toBe(1);
  const thumb = page.locator('[data-thumbnail-focus-container]').first();
  await thumb.click();
  await app.viewer.waitForAsset(one);
  await app.viewer.backButton.click();
  await expect(page).toHaveURL(Route.photos());
  await expect(sort).toHaveValue('random');
  await page.getByRole('button', { name: 'shuffle_photos' }).click();
  await expect.poll(() => api.searchRandom.calls.length).toBe(2);
  await page.getByRole('group', { name: 'media_type' }).getByRole('button', { name: 'videos' }).click();
  await page.getByRole('button', { name: 'only_favorites' }).click();
  await expect.poll(() => api.searchRandom.calls.at(-1)?.body).toMatchObject({ type: 'VIDEO', isFavorite: true });
  await page.reload();
  await expect(sort).toHaveValue('random');
  await expect.poll(() => api.searchRandom.calls.at(-1)?.body).toMatchObject({ type: 'VIDEO', isFavorite: true });
  await sort.selectOption('latest');
  await page.reload();
  await expect(sort).toHaveValue('latest');
  await expect.poll(() => api.getTimeBuckets.calls.at(-1)?.params?.isFavorite).toBe(true);
  expect(api.searchRandom).toHaveBeenCalledWith({ body: expect.objectContaining({ type: AssetTypeEnum.Image }) });
  expect(api.searchRandom).toHaveBeenCalledWith({ body: expect.objectContaining({ type: AssetTypeEnum.Video }) });
  expect(api.searchRandom).toHaveBeenCalledWith({
    body: expect.objectContaining({ type: AssetTypeEnum.Video, isFavorite: true }),
  });
});
