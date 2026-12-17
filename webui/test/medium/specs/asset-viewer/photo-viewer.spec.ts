import { Route } from '#lib/route.ts';
import { factory } from '#test/common/factories.ts';
import { expect, test } from '#test/medium/fixtures.ts';
import type { Page } from '@playwright/test';
import { readFileSync } from 'node:fs';

const zoomIn = async (page: Page) => {
  const { width, height } = page.viewportSize()!;
  await page.mouse.move(width / 2, height / 2);
  await page.mouse.wheel(0, -1);
};

test.describe('photo viewer', () => {
  /** 本文件只验收图片查看器，明确处理Fork地名并隔离场景叠放查询。 */
  test.beforeEach(async ({ page, api }) => {
    api.on({ getForkLocalizedNames: () => ({ json: [] }) });
    await page.addInitScript(() => {
      if (location.protocol.startsWith('http')) localStorage.setItem('immich.scene-stacks', 'false');
    });
  });
  test('plays a muted live photo once and returns to the still', async ({ page, data, api, app }) => {
    const asset = factory.asset({ livePhotoVideoId: factory.asset().id });
    data.addAssets(asset);
    api.on({
      playAssetVideo: () => ({ body: readFileSync('test/medium/fixtures/panorama.mp4'), contentType: 'video/mp4' }),
    });
    await page.goto(Route.viewAsset({ id: asset.id }));
    const video = page.getByTestId('viewer-content').locator('video');
    await expect(video).toHaveCSS('opacity', '1');
    await expect(video).toHaveJSProperty('muted', true);
    await expect(video).toHaveJSProperty('loop', false);
    await expect(video).toHaveCount(0);
    await expect(app.viewer.image('preview')).toBeVisible();
    expect(api.playAssetVideo.calls).toHaveLength(1);
  });

  test('keeps the still when live playback fails', async ({ page, data, api, app, logger }) => {
    const asset = factory.asset({ livePhotoVideoId: factory.asset().id });
    data.addAssets(asset);
    api.on({ playAssetVideo: () => ({ status: 404 }) });
    await page.goto(Route.viewAsset({ id: asset.id }));
    await expect.poll(() => api.playAssetVideo.calls.length).toBe(1);
    await expect(page.getByTestId('viewer-content').locator('video')).toHaveCount(0);
    expect(logger.error).toHaveBeenCalledWith(/404/);
    await expect(app.viewer.image('preview')).toBeVisible();
  });

  test('respects the autoplay preference for live photos', async ({ page, data, api, app }) => {
    const asset = factory.asset({ livePhotoVideoId: factory.asset().id });
    data.addAssets(asset);
    await page.addInitScript((id) => {
      if (location.pathname.endsWith(id)) localStorage.setItem('auto-play-video', 'false');
    }, asset.id);
    await page.goto(Route.viewAsset({ id: asset.id }));
    await app.viewer.waitForAsset(asset);
    expect(api.playAssetVideo.calls).toHaveLength(0);
    await page.evaluate(() => localStorage.removeItem('auto-play-video'));
  });

  test('stops on navigation and previews again on return', async ({ page, data, api, app }) => {
    const live = factory.asset({
      livePhotoVideoId: factory.asset().id,
      fileCreatedAt: '2025-04-02T12:00:00.000Z',
      localDateTime: '2025-04-02T12:00:00.000Z',
    });
    const still = factory.asset({
      fileCreatedAt: '2025-04-01T12:00:00.000Z',
      localDateTime: '2025-04-01T12:00:00.000Z',
    });
    data.addAssets([live, still]);
    api.on({
      playAssetVideo: () => ({ body: readFileSync('test/medium/fixtures/panorama.mp4'), contentType: 'video/mp4' }),
    });
    await page.goto(Route.viewAsset({ id: live.id }));
    const video = page.getByTestId('viewer-content').locator('video');
    await expect(video).toHaveCSS('opacity', '1');
    await app.viewer.nextButton.click();
    await app.viewer.waitForAsset(still);
    await expect(video).toHaveCount(0);
    await app.viewer.previousButton.click();
    await expect(video).toHaveCSS('opacity', '1');
  });

  test('fits a high resolution preview to the viewport before zooming', async ({ page, data, api, app }) => {
    const asset = factory.asset({ width: 6048, height: 4032 });
    data.addAssets(asset);
    await page.addInitScript(() => {
      if (location.protocol.startsWith('http')) localStorage.setItem('IMAGE_RASTER.MAX_PIXELS', '16000000');
    });
    try {
      await page.goto(Route.viewAsset({ id: asset.id }));
      const preview = app.viewer.image('preview');
      await expect(preview).toBeVisible();
      const sizes = await preview.evaluate((el) => [el.clientWidth, Math.round(el.getBoundingClientRect().width)]);
      expect(Math.abs(sizes[0] - sizes[1])).toBeLessThanOrEqual(1);
      expect(api.downloadAsset.calls).toHaveLength(0);
      await zoomIn(page);
      await expect(app.viewer.image('original')).toBeVisible();
    } finally {
      await page.evaluate(() => localStorage.removeItem('IMAGE_RASTER.MAX_PIXELS'));
    }
  });

  test('loads the original when zoomed and right-click targets the image', async ({ page, data, api, app }) => {
    const asset = factory.asset();
    data.addAssets(asset);
    await page.goto(Route.viewAsset({ id: asset.id }));
    await expect(app.viewer.image('preview')).toHaveAttribute('src', /.+/);

    const box = (await app.viewer.image('preview').boundingBox())!;
    const tagAtCenter = await page.evaluate(({ x, y }) => document.elementFromPoint(x, y)?.tagName, {
      x: box.x + box.width / 2,
      y: box.y + box.height / 2,
    });
    expect(tagAtCenter).toBe('IMG');

    await zoomIn(page);
    await expect(app.viewer.image('original')).toHaveAttribute('src', /original/);
    expect(api.downloadAsset).toHaveBeenCalledWith({ params: expect.objectContaining({ id: asset.id }) });
  });

  test('zoom loads the fullsize rendition for a non-web original', async ({ page, data, api, app }) => {
    const asset = factory.asset({ originalFileName: 'test.arw', originalMimeType: 'image/x-sony-arw' });
    data.addAssets(asset);
    await page.goto(Route.viewAsset({ id: asset.id }));
    await expect(app.viewer.image('preview')).toHaveAttribute('src', /.+/);

    await zoomIn(page);
    await expect(app.viewer.image('original')).toHaveAttribute('src', /fullsize/);
    expect(api.viewAsset).toHaveBeenCalledWith({ params: expect.objectContaining({ id: asset.id, size: 'fullsize' }) });
  });
});
