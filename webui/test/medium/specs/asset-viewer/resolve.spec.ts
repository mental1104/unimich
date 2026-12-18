import { Route } from '#lib/route.ts';
import { factory } from '#test/common/factories.ts';
import { expect, test } from '#test/medium/fixtures.ts';
import { AssetTypeEnum } from '@immich/sdk';
import { createHash } from 'node:crypto';
import { readFileSync } from 'node:fs';

test('Resolve exports open their parent video without a photo editing project', async ({ page, data, api }) => {
  const video = readFileSync('test/medium/fixtures/panorama.mp4');
  const [latest, root] = ['latest.mov', 'first.mov'].map((originalFileName) =>
    factory.asset({ originalFileName, type: AssetTypeEnum.Video }),
  );
  const stack = factory.stack({ assets: [latest, root] });
  data.addStacks(stack);
  api.on({
    getForkLocalizedNames: () => ({ json: [] }),
    playAssetVideo: () => ({ body: video, contentType: 'video/mp4' }),
    downloadAsset: () => ({ body: video, contentType: 'video/mp4' }),
  });
  await page.route('**/api/fork/scene-stacks/query', (r) => r.fulfill({ json: { groups: [] } }));
  await page.route('**/api/fork/photo-versions/query', (r) => r.fulfill({ json: [] }));
  const token = createHash('sha256')
    .update(stack.id + ':' + root.id)
    .digest('hex');
  await page.route('**/api/assets/*/metadata', (r) =>
    r.fulfill({
      json: r.request().url().includes(latest.id) ? [{ key: 'fork.version-lineage', value: { parents: [token] } }] : [],
    }),
  );
  await page.goto(Route.viewAsset({ id: latest.id }));
  await page.getByTestId('viewer-versions').click();
  const panel = page.getByTestId('version-panel');
  await expect(panel.getByRole('button', { name: 'version_picker.path' })).toHaveCount(1);
  await panel
    .getByRole('button', { name: /first.mov/ })
    .first()
    .click();
  await expect(panel.getByRole('link', { name: /version_picker.edit/ })).toHaveCount(0);
  await panel.getByRole('button', { name: 'version_picker.path' }).first().click();
  await expect(page.getByRole('dialog', { name: 'version_picker.picker' }).locator('video')).toHaveCount(2);
});
