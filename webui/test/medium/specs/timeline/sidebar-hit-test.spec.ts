import { Route } from '#lib/route.ts';
import { factory } from '#test/common/factories.ts';
import { expect, test } from '#test/medium/fixtures.ts';

for (const route of [Route.randomPhotos(), Route.photos()]) {
  for (const width of [240, 320, 480, 800]) {
    test(`sidebar blocks thumbnail hover and clicks on ${route} at ${width}px`, async ({
      page,
      data,
      api,
      app,
    }, testInfo) => {
      await page.setViewportSize({ width, height: 640 });
      api.on({ getForkLocalizedNames: () => ({ json: [] }) });
      await page.addInitScript(() => {
        if (location.protocol.startsWith('http')) localStorage.setItem('immich.scene-stacks', 'false');
      });
      const asset = factory.asset({ ownerId: data.user.id, width: 1200, height: 800 });
      data.addAssets(asset);
      api.on({ searchRandom: () => ({ json: [asset] }) });
      await page.goto(route);
      if (route === Route.randomPhotos()) {
        expect(api.searchRandom).toHaveBeenCalledWith({
          body: {
            type: 'IMAGE',
            visibility: 'timeline',
            size: 60,
            withDeleted: false,
            forkShuffle: { seed: expect.any(Number) },
          },
        });
      }
      const thumbnail = app.timeline.thumbnail(asset);
      await expect(thumbnail).toBeVisible();
      await page.getByRole('button', { name: 'main_menu', exact: true }).click();
      const sidebar = page.getByTestId('sidebar-parent');
      await expect(sidebar).not.toHaveAttribute('inert');
      await expect(sidebar).toHaveCSS('width', `${Math.min(width, 256)}px`);

      // 在真实缩略图与侧栏的重叠区命中测试，覆盖浮层和选择按钮的较高 z-index。
      const points = await thumbnail.evaluate((element) => {
        const rect = element.getBoundingClientRect();
        return [
          { x: rect.left + 12, y: rect.top + 12 },
          { x: rect.left + 48, y: rect.top + rect.height / 2 },
        ];
      });
      for (const point of points) {
        expect(point.x).toBeLessThan(256);
        await page.mouse.move(point.x, point.y);
        expect(await thumbnail.evaluate((element) => element.matches(':hover'))).toBe(false);
        expect(await page.evaluate(({ x, y }) => !!document.elementFromPoint(x, y)?.closest('#sidebar'), point)).toBe(
          true,
        );
      }
      // 拦截侧栏链接默认跳转，以便在原页断言点击不会选中或打开背后的照片。
      await sidebar.evaluate((element) => element.addEventListener('click', (event) => event.preventDefault()));
      await page.keyboard.down('Control');
      await page.mouse.click(points[0].x, points[0].y);
      await page.keyboard.up('Control');
      await expect(thumbnail).not.toHaveAttribute('data-selected', 'true');
      await expect(page).toHaveURL(route);
      if (width === 320 && route === Route.randomPhotos()) {
        await page.screenshot({ path: testInfo.outputPath('sidebar-320.png') });
      }
      await page.keyboard.press('Escape');
      await expect(sidebar).toHaveAttribute('inert');
      await thumbnail.click();
      await app.viewer.waitForAsset(asset);
      await app.viewer.backButton.click();
    });
  }
}
