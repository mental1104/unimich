import { Route } from '#lib/route.ts';
import { factory } from '#test/common/factories.ts';
import { expect, test } from '#test/medium/fixtures.ts';
import { Buffer } from 'node:buffer';

/** 所有图片和API均使用合成夹具，球形预览不得写资产或请求真实原片。 */
test.beforeEach(async ({ page, api }) => {
  // 夹具复用同一worker页面；恢复桌面尺寸，避免上一场景的窄屏隐藏本场景侧栏入口。
  await page.setViewportSize({ width: 1280, height: 720 });
  api.on({ getForkLocalizedNames: () => ({ json: [] }) });
  await page.addInitScript(() => {
    if (location.protocol.startsWith('http')) localStorage.setItem('immich.scene-stacks', 'false');
  });
});

for (const wasm of [true, false]) {
  /** 已确认全景变为正方形；普通2:1仍按原比例，两个布局后端的交互和缓存语义一致。 */
  test(`renders square panorama cards with ${wasm ? 'WASM' : 'JavaScript'} layout and preserves interactions`, async ({
    page,
    data,
    api,
    app,
  }) => {
    // TUNABLES在模块初始化时读取LAYOUT.WASM，必须在真正加载页面前设置。
    await page.addInitScript((value) => {
      if (location.protocol.startsWith('http')) localStorage.setItem('LAYOUT.WASM', value);
    }, String(wasm));
    const assets = [
      factory.asset({
        ownerId: data.user.id,
        width: 1200,
        height: 600,
        fileCreatedAt: '2026-11-01T12:00:00Z',
        exifInfo: { projectionType: 'EQUIRECTANGULAR' },
      }),
      ...[11_904, 5888].map((width) =>
        factory.asset({
          ownerId: data.user.id,
          width,
          height: width / 2,
          fileCreatedAt: '2026-11-01T12:00:00Z',
          originalFileName: 'stitched.JPG',
          exifInfo: { make: 'Arashi Vision', model: 'Insta360 X5', exifImageWidth: width, exifImageHeight: width / 2 },
        }),
      ),
      factory.asset({ ownerId: data.user.id, width: 1200, height: 600, fileCreatedAt: '2026-11-01T12:00:00Z' }),
    ];
    data.addAssets(assets);
    const png = await page.evaluate(() => {
      const canvas = document.createElement('canvas');
      canvas.width = 512;
      canvas.height = 256;
      const context = canvas.getContext('2d')!;
      context.fillStyle = '#4080c0';
      context.fillRect(0, 0, 512, 128);
      context.fillStyle = '#805020';
      context.fillRect(0, 128, 512, 128);
      return canvas.toDataURL('image/png').split(',', 2)[1];
    });
    // 所有缩略图均由同源合成纹理响应，不请求真实照片。
    api.on({
      viewAsset: () => ({ body: Buffer.from(png, 'base64'), contentType: 'image/png' }),
      searchAssets: () => ({
        json: {
          assets: { count: 2, total: 2, items: assets.slice(1, 3), facets: [], nextPage: null, nextCursor: null },
          albums: { count: 0, total: 0, items: [], facets: [] },
        },
      }),
    });
    await page.goto(Route.photos());
    for (const asset of assets.slice(0, 3)) {
      await expect(app.timeline.thumbnail(asset).getByTestId('panorama-sphere-thumbnail')).toBeVisible();
      await expect(app.timeline.thumbnail(asset).getByTestId('thumbhash')).toHaveCount(0);
      const box = (await app.timeline.thumbnail(asset).boundingBox())!;
      expect(box.width / box.height).toBeCloseTo(1, 1);
    }
    await expect(app.timeline.thumbnail(assets[3]).getByTestId('panorama-sphere-thumbnail')).toHaveCount(0);
    const ordinaryBox = (await app.timeline.thumbnail(assets[3]).boundingBox())!;
    expect(ordinaryBox.width / ordinaryBox.height).toBeCloseTo(2, 1);
    expect(await page.evaluate(() => localStorage.getItem('LAYOUT.WASM'))).toBe(String(wasm));
    expect(api.searchAssets.calls.length).toBe(1);
    expect(api.getAssetInfo.calls).toHaveLength(0);
    await app.timeline.thumbnail(assets[1]).click({ modifiers: ['ControlOrMeta'] });
    await expect(app.timeline.thumbnail(assets[1])).toHaveAttribute('data-selected', 'true');
    await app.timeline.thumbnail(assets[1]).click({ button: 'right' });
    await expect(page.getByRole('menu', { name: 'actions', exact: true })).toBeVisible();
    await page.keyboard.press('Escape');
    await page.keyboard.press('Escape');
    expect(api.updateAsset.calls).toHaveLength(0);
    expect(api.updateAssets.calls).toHaveLength(0);
    // 同一SPA内重新挂载复用球形缓存；延迟原缩略图，确保球形onload本身能移除Thumbhash覆盖层。
    api.on({
      viewAsset: async () => {
        await new Promise((resolve) => setTimeout(resolve, 500));
        return { body: Buffer.from(png, 'base64'), contentType: 'image/png' };
      },
    });
    await page.getByRole('group', { name: 'media_type' }).getByRole('button', { name: 'videos', exact: true }).click();
    await expect(app.timeline.thumbnail(assets[0])).toHaveCount(0);
    await page.getByRole('group', { name: 'media_type' }).getByRole('button', { name: 'photos', exact: true }).click();
    for (const asset of assets.slice(0, 3)) {
      await expect(app.timeline.thumbnail(asset).getByTestId('panorama-sphere-thumbnail')).toBeVisible();
      await expect(app.timeline.thumbnail(asset).getByTestId('thumbhash')).toHaveCount(0);
    }
    expect(api.searchAssets.calls).toHaveLength(1);
    await page.setViewportSize({ width: 390, height: 844 });
    await expect(app.timeline.thumbnail(assets[0])).toBeVisible();
  });
}

/** 源纹理不是完整2:1时安全保留普通图片；增强失败不产生错误面板或禁用原卡片。 */
test('keeps the standard thumbnail when a panorama texture cannot be projected', async ({ page, data, api, app }) => {
  const asset = factory.asset({
    ownerId: data.user.id,
    width: 1200,
    height: 600,
    exifInfo: { projectionType: 'EQUIRECTANGULAR' },
  });
  data.addAssets(asset);
  const png = await page.evaluate(() => {
    const canvas = document.createElement('canvas');
    canvas.width = canvas.height = 64;
    canvas.getContext('2d')!.fillRect(0, 0, 64, 64);
    return canvas.toDataURL('image/png').split(',', 2)[1];
  });
  api.on({ viewAsset: () => ({ body: Buffer.from(png, 'base64'), contentType: 'image/png' }) });
  await page.goto(Route.photos());
  const thumbnail = app.timeline.thumbnail(asset);
  await expect(thumbnail.locator('img').first()).toBeVisible();
  await expect(thumbnail.getByTestId('panorama-sphere-thumbnail')).toHaveCount(0);
  await thumbnail.click({ button: 'right' });
  await expect(page.getByRole('menu', { name: 'actions', exact: true })).toBeVisible();
  expect(api.updateAsset.calls).toHaveLength(0);
});
