import { Route } from '#lib/route.ts';
import { factory } from '#test/common/factories.ts';
import { expect, test } from '#test/medium/fixtures.ts';

/** 合成 SVG 使用原有 mock 媒体协议；页面、缩放和图像加载均运行真实生产构建。 */
test.beforeEach(async ({ page, api }) => {
  await page.setViewportSize({ width: 1280, height: 800 });
  api.on({ getForkLocalizedNames: () => ({ json: [] }) });
  await page.addInitScript(() => {
    if (location.protocol.startsWith('http')) localStorage.setItem('immich.scene-stacks', 'false');
  });
});

for (const originalMimeType of ['image/svg+xml', 'image/svg']) {
  /** 点开即请求原图，底色控件和滚轮缩放不写资产数据。 */
  test(`previews and zooms ${originalMimeType}`, async ({ page, data, api, app }) => {
    const asset = factory.asset({ ownerId: data.user.id, originalFileName: 'pelican.svg', originalMimeType });
    data.addAssets(asset);
    await page.goto(Route.viewAsset({ id: asset.id }));
    await expect(app.viewer.image('preview')).toHaveAttribute('src', /original/);
    expect(api.downloadAsset).toHaveBeenCalledWith({ params: expect.objectContaining({ id: asset.id }) });
    const background = page.getByRole('combobox', { name: 'svg_preview.background' });
    await expect(background).toBeVisible();
    await expect(background).toHaveValue('checkerboard');
    await background.selectOption('light');
    await expect(page.locator('[data-background="light"]')).toBeVisible();
    await background.selectOption('dark');
    await expect(page.locator('[data-background="dark"]')).toBeVisible();
    const image = app.viewer.image('preview');
    const initial = await image.boundingBox();
    await page.mouse.move(640, 400);
    for (let index = 0; index < 90; index++) await page.mouse.wheel(0, -100);
    await expect(app.viewer.image('original')).toHaveAttribute('src', /original/);
    await expect
      .poll(async () => (await app.viewer.image('original').boundingBox())!.width / initial!.width)
      .toBeGreaterThan(10);
    await expect
      .poll(async () => (await app.viewer.image('original').boundingBox())!.width / initial!.width)
      .toBeLessThanOrEqual(50.01);
    const beforeDrag = (await app.viewer.image('original').boundingBox())!;
    await page.mouse.down();
    await page.mouse.move(690, 440, { steps: 5 });
    await page.mouse.up();
    const afterDrag = (await app.viewer.image('original').boundingBox())!;
    expect(Math.abs(afterDrag.x - beforeDrag.x) + Math.abs(afterDrag.y - beforeDrag.y)).toBeGreaterThan(20);
    expect(api.updateAsset.calls).toHaveLength(0);
    expect(api.updateAssets.calls).toHaveLength(0);
  });
}

/** 普通照片仍用位图预览，放大最多10倍，不出现SVG控件。 */
test('keeps raster zoom and controls unchanged', async ({ page, data, app }) => {
  const asset = factory.asset({ ownerId: data.user.id, originalMimeType: 'image/jpeg' });
  data.addAssets(asset);
  await page.goto(Route.viewAsset({ id: asset.id }));
  await expect(app.viewer.image('preview')).toHaveAttribute('src', /size=preview/);
  await expect(page.getByRole('combobox', { name: 'svg_preview.background' })).toHaveCount(0);
  const initial = (await app.viewer.image('preview').boundingBox())!;
  await page.mouse.move(640, 400);
  for (let index = 0; index < 90; index++) await page.mouse.wheel(0, -100);
  await expect(app.viewer.image('original')).toHaveAttribute('src', /original/);
  await expect
    .poll(async () => (await app.viewer.image('original').boundingBox())!.width / initial.width)
    .toBeLessThanOrEqual(10.01);
});

/** 同一查看器内切换格式时必须重建缩放限制和清理手势订阅，不能依赖刷新页面恢复。 */
test('resets vector zoom when navigating to a photo and back', async ({ page, data, app }) => {
  const vector = factory.asset({
    ownerId: data.user.id,
    originalMimeType: 'image/svg+xml',
    fileCreatedAt: '2026-11-30T13:00:00Z',
  });
  const photo = factory.asset({
    ownerId: data.user.id,
    originalMimeType: 'image/jpeg',
    fileCreatedAt: '2026-11-30T12:00:00Z',
  });
  data.addAssets([vector, photo]);
  await page.goto(Route.photos());
  await app.timeline.thumbnail(vector).click();
  await expect(app.viewer.image('preview')).toHaveAttribute('src', /original/);
  await page.mouse.move(640, 400);
  for (let index = 0; index < 90; index++) await page.mouse.wheel(0, -100);
  await app.viewer.nextButton.click();
  await expect(app.viewer.image('preview')).toHaveAttribute('src', /size=preview/);
  await expect(page.getByRole('combobox', { name: 'svg_preview.background' })).toHaveCount(0);
  const initial = (await app.viewer.image('preview').boundingBox())!;
  await page.mouse.move(640, 400);
  for (let index = 0; index < 90; index++) await page.mouse.wheel(0, -100);
  await expect
    .poll(async () => (await app.viewer.image('original').boundingBox())!.width / initial.width)
    .toBeLessThanOrEqual(10.01);
  await app.viewer.previousButton.click();
  await expect(page.getByRole('combobox', { name: 'svg_preview.background' })).toBeVisible();
  await expect(app.viewer.image('preview')).toHaveAttribute('src', /original/);
});

for (const permissions of [
  { allowDownload: false, showMetadata: true },
  { allowDownload: true, showMetadata: false },
]) {
  /** 真实分享页面即使高倍放大也只能取预览，不请求被禁止的原图。 */
  test(`retains SVG share restrictions ${JSON.stringify(permissions)}`, async ({ page, context, data, api, app }) => {
    const asset = factory.asset({ ownerId: data.user.id, originalMimeType: 'image/svg+xml' });
    const link = factory.sharedLink({ ...permissions, assets: [asset] });
    data.addAssets(asset).addSharedLinks(link);
    await context.clearCookies();
    await page.goto(Route.viewSharedLink({ key: link.key }));
    await expect(app.viewer.image('preview')).toHaveAttribute('src', /size=preview/);
    await page.mouse.move(640, 400);
    await page.mouse.wheel(0, -100);
    await expect(app.viewer.image('original')).toHaveAttribute('src', /size=preview/);
    expect(api.downloadAsset.calls).toHaveLength(0);
  });
}
