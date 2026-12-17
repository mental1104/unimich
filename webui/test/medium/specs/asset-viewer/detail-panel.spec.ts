import { Route } from '#lib/route.ts';
import { factory } from '#test/common/factories.ts';
import { expect, test } from '#test/medium/fixtures.ts';
import { SharedLinkType } from '@immich/sdk';

test.beforeEach(async ({ context, api }) => {
  api.on({ getForkLocalizedNames: () => ({ json: [] }) });
  await context.route('**/api/fork/scene-stacks/query', (route) => route.fulfill({ json: { groups: [] } }));
});

// 同一 worker 复用页面，避免上个用例的侧栏开关影响下一次点击。
test.afterEach(async ({ page }) => {
  await page.evaluate(() => localStorage.removeItem('asset-viewer-state'));
});

test.describe('detail panel', () => {
  test('white balance follows photo details and hides missing fields', async ({ page, data, app, api }) => {
    const full = factory.asset({ fileCreatedAt: '2024-06-03T12:00:00.000Z' });
    const partial = factory.asset({
      fileCreatedAt: '2024-06-02T12:00:00.000Z',
      exifInfo: { make: null, model: null, fNumber: null, exposureTime: null, iso: null, focalLength: null },
    });
    const older = factory.asset({ fileCreatedAt: '2024-06-01T12:00:00.000Z' });
    data.addAssets([full, partial, older]);
    api.on({
      getAssetInfo: ({ params }) => {
        const asset = data.getAsset(params.id)!;
        const whiteBalance =
          params.id === full.id
            ? { mode: 'Auto1', temperature: 5580, fineTune: '+1 / -2' }
            : params.id === partial.id
              ? { mode: 'Manual', fineTune: '0 / 0' }
              : undefined;
        return { json: { ...asset, exifInfo: { ...asset.exifInfo, whiteBalance } } };
      },
    });
    await page.goto(Route.viewAsset({ id: full.id }));
    await app.viewer.waitForAsset(full);
    await app.viewer.openDetailPanel();
    await page.getByTestId('capture-tab').click();
    const settings = app.viewer.detailPanel.getByLabel('white_balance', { exact: true });
    await expect(settings.locator('dt')).toHaveText([
      'white_balance',
      'white_balance_temperature',
      'white_balance_fine_tune',
    ]);
    await expect(settings.locator('dd')).toHaveText(['white_balance_auto 1', '5580 K', '+1 / -2']);
    api.emit('on_asset_update', { ...full, exifInfo: { ...full.exifInfo, description: 'updated' } });
    await app.viewer.detailPanel.getByRole('button', { name: 'info', exact: true }).click();
    await expect(app.viewer.description).toHaveValue('updated');
    await page.getByTestId('capture-tab').click();
    await expect(settings.locator('dd')).toHaveText(['white_balance_auto 1', '5580 K', '+1 / -2']);
    api.emit('on_asset_update', {
      ...full,
      checksum: 'changed-source',
      exifInfo: { ...full.exifInfo, description: 'new source' },
    });
    await app.viewer.detailPanel.getByRole('button', { name: 'info', exact: true }).click();
    await expect(app.viewer.description).toHaveValue('new source');
    await page.getByTestId('capture-tab').click();
    await expect(settings).toHaveCount(0);
    await app.viewer.nextButton.click();
    await app.viewer.waitForAsset(partial);
    await expect(settings.locator('dd')).toHaveText(['white_balance_manual', '0 / 0']);
    await app.viewer.nextButton.click();
    await app.viewer.waitForAsset(older);
    await expect(settings).toHaveCount(0);
  });

  test('description edits persist after closing and reopening the panel', async ({ page, data, api, app }) => {
    const asset = factory.asset();
    data.addAssets(asset);
    await page.goto(Route.viewAsset({ id: asset.id }));
    await app.viewer.waitForAsset(asset);

    await app.viewer.infoButton.click();
    await app.viewer.description.fill('new description');
    await expect(app.viewer.description).toHaveValue('new description');

    await app.viewer.infoButton.click();
    await expect(app.viewer.description).not.toBeVisible();
    expect(api.updateAsset).toHaveBeenCalledWith({
      params: { id: asset.id },
      body: { description: 'new description' },
    });

    api.emit('on_asset_update', data.getAsset(asset.id));
    await app.viewer.infoButton.click();
    await expect(app.viewer.description).toHaveValue('new description');
  });

  test('date editor shows the asset zone and keeps a chosen one', async ({ page, data, app, api }) => {
    const asset = factory.asset({
      fileCreatedAt: '2025-12-01T18:30:00.000Z',
      localDateTime: '2025-12-01T11:30:00.000Z',
      exifInfo: { dateTimeOriginal: '2025-12-01T18:30:00.000Z', timeZone: 'America/Denver' },
    });
    data.addAssets(asset);
    await page.goto(Route.viewAsset({ id: asset.id }));
    await app.viewer.waitForAsset(asset);

    await app.viewer.infoButton.click();
    await app.viewer.editDateButton.click();
    await expect(app.dialog).toBeVisible();

    await expect(app.viewer.changeDate.dateInput).toHaveValue('2025-12-01T11:30');
    await expect(app.viewer.changeDate.timezoneInput).toHaveValue('America/Denver (-07:00)');

    await app.viewer.changeDate.timezoneInput.fill('Pacific/Pitcairn');
    await page.keyboard.press('ArrowDown');
    await page.keyboard.press('Enter');
    await expect(app.viewer.changeDate.timezoneInput).toHaveValue('Pacific/Pitcairn (-08:00)');

    await app.viewer.changeDate.dateInput.fill('2025-12-01T12:00');
    await expect(app.viewer.changeDate.timezoneInput).toHaveValue('Pacific/Pitcairn (-08:00)');
    api.on({
      updateAsset: () => ({
        json: {
          ...asset,
          fileCreatedAt: '2025-12-01T20:00:00.000Z',
          localDateTime: '2025-12-01T12:00:00.000Z',
          exifInfo: { dateTimeOriginal: '2025-12-01T20:00:00.000Z', timeZone: 'UTC-8' },
        },
      }),
    });
    await app.dialog.getByRole('button', { name: 'confirm', exact: true }).click();
    await expect(app.dialog).toHaveCount(0);
    expect(api.updateAsset).toHaveBeenCalledWith({
      params: { id: asset.id },
      body: { dateTimeOriginal: '2025-12-01T12:00:00.000-08:00' },
    });
    // 不发送 WebSocket 消息，再次编辑应读取刚保存的服务端时间。
    await app.viewer.editDateButton.click();
    await expect(app.viewer.changeDate.dateInput).toHaveValue('2025-12-01T12:00');
    await expect(app.viewer.changeDate.timezoneInput).toHaveValue('UTC-8 (-08:00)');
    await page.keyboard.press('Escape');
  });

  test('location editor clamps coordinates to the valid range', async ({ data, api, app, page }) => {
    const asset = factory.asset({
      exifInfo: { latitude: 38.97, longitude: -109.71, city: 'Thompson Springs', country: 'United States' },
    });
    data.addAssets(asset);
    await page.goto(Route.viewAsset({ id: asset.id }));
    await app.viewer.waitForAsset(asset);

    await app.viewer.openDetailPanel();
    const card = page.getByTestId('detail-location');
    await expect(card.getByTestId('detail-location-caption')).toContainText('Thompson Springs');
    await expect(card.getByTestId('detail-location-open')).toHaveAttribute(
      'href',
      Route.map({ lat: 38.97, lng: -109.71, zoom: 15 }),
    );
    await expect(card.locator('.maplibregl-marker img')).toHaveAttribute(
      'src',
      new RegExp(asset.id + '/thumbnail.*size=thumbnail'),
    );
    await app.viewer.editLocationButton.click();
    await app.viewer.changeLocation.latitudeInput.fill('95');
    await expect(app.viewer.changeLocation.latitudeInput).toHaveValue('90');
    await app.viewer.changeLocation.longitudeInput.fill('-200');
    await expect(app.viewer.changeLocation.longitudeInput).toHaveValue('-180');
    await app.viewer.changeLocation.confirmButton.click();

    expect(api.updateAsset).toHaveBeenCalledWith({ params: { id: asset.id }, body: { latitude: 90, longitude: -180 } });
  });

  test('opens on a shared link and stays closed when metadata is hidden', async ({ page, context, data, app }) => {
    const asset = factory.asset({
      exifInfo: { latitude: 51.48, longitude: 0, city: 'Greenwich', country: 'United Kingdom' },
    });
    const other = factory.asset();
    const visible = factory.sharedLink({ type: SharedLinkType.Individual, assets: [asset, other] });
    const hidden = factory.sharedLink({ type: SharedLinkType.Individual, assets: [asset, other], showMetadata: false });
    data.addSharedLinks(visible).addSharedLinks(hidden);
    await context.clearCookies();

    await page.goto(`${Route.viewSharedLink({ key: visible.key })}/photos/${asset.id}`);
    await app.viewer.waitForAsset(asset);
    await expect(app.viewer.infoButton).toBeVisible();
    await page.keyboard.press('i');
    await expect(app.viewer.detailPanel).toBeVisible();
    await expect(page.getByTestId('detail-location-caption')).toContainText('Greenwich');
    await expect(page.getByTestId('detail-location-map')).toBeVisible();
    await expect(page.getByTestId('detail-location-open')).toHaveCount(0);
    await expect(app.viewer.editLocationButton).toHaveCount(0);
    await page.keyboard.press('i');
    await expect(app.viewer.detailPanel).toHaveCount(0);

    await page.goto(`${Route.viewSharedLink({ key: hidden.key })}/photos/${asset.id}`);
    await app.viewer.waitForAsset(asset);
    await expect(app.viewer.infoButton).toHaveCount(0);
    await page.keyboard.press('i');
    await expect(app.viewer.detailPanel).toHaveCount(0);
  });

  test('description follows the asset and a draft is saved, not carried over', async ({ page, data, api, app }) => {
    const [first, second] = [
      factory.asset({ fileCreatedAt: '2024-06-02T12:00:00.000Z', exifInfo: { description: 'first description' } }),
      factory.asset({ fileCreatedAt: '2024-06-01T12:00:00.000Z', exifInfo: { description: 'second description' } }),
    ];
    data.addAssets([first, second]);
    await page.goto(Route.viewAsset({ id: first.id }));
    await app.viewer.waitForAsset(first);

    await app.viewer.infoButton.click();
    await expect(app.viewer.description).toHaveValue('first description');

    await app.viewer.nextButton.click();
    await app.viewer.waitForAsset(second);
    await expect(app.viewer.description).toHaveValue('second description');

    await app.viewer.description.fill('unsaved draft');
    await app.viewer.previousButton.click();
    await app.viewer.waitForAsset(first);
    await expect(app.viewer.description).toHaveValue('first description');
    expect(api.updateAsset).toHaveBeenCalledWith({ params: { id: second.id }, body: { description: 'unsaved draft' } });
  });

  test('shows the star rating when ratings are enabled', async ({ page, data, app }) => {
    data.setPreferences(factory.preferences({ ratings: { enabled: true } }));
    const asset = factory.asset({ exifInfo: { rating: 3 } });
    data.addAssets(asset);
    await page.goto(Route.viewAsset({ id: asset.id }));
    await app.viewer.waitForAsset(asset);

    await app.viewer.infoButton.click();
    await expect(app.viewer.rating).toBeVisible();
    await expect(app.viewer.rating.getByRole('radio', { checked: true })).toHaveValue('3');
  });

  test('groups available camera settings without job controls', async ({ page, data, app }) => {
    const asset = factory.asset({
      exifInfo: { fNumber: 2.8, exposureTime: null, iso: null, focalLength: 35, lensModel: 'Example 35mm' },
    });
    data.addAssets(asset);
    await page.goto(Route.viewAsset({ id: asset.id }));
    await app.viewer.waitForAsset(asset);
    await app.viewer.openDetailPanel();
    await page.getByTestId('capture-tab').click();
    const panel = app.viewer.detailPanel;
    await expect(panel.getByRole('link', { name: 'Example 35mm' })).toBeVisible();
    await expect(panel.locator('dl dd')).toHaveText(['ƒ/2.8', '35 mm']);
    await expect(panel.getByRole('region', { name: 'asset_processing_tasks' })).toHaveCount(0);
  });
  test('camera follows the asset when moving to the next one', async ({ page, data, app }) => {
    const [canon, nikon] = [
      factory.asset({ fileCreatedAt: '2024-06-02T12:00:00.000Z', exifInfo: { make: 'Canon', model: 'EOS R5' } }),
      factory.asset({ fileCreatedAt: '2024-06-01T12:00:00.000Z', exifInfo: { make: 'Nikon', model: 'Z6' } }),
    ];
    data.addAssets([canon, nikon]);
    await page.goto(Route.viewAsset({ id: canon.id }));
    await app.viewer.waitForAsset(canon);
    await app.viewer.openDetailPanel();
    await page.getByTestId('capture-tab').click();
    await expect(app.viewer.detailPanel.getByText('Canon EOS R5')).toBeVisible();

    await app.viewer.nextButton.click();
    await app.viewer.waitForAsset(nikon);

    await expect(app.viewer.detailPanel.getByText('Nikon Z6')).toBeVisible();
    await expect(app.viewer.detailPanel.getByText('Canon EOS R5')).toHaveCount(0);
  });

  test('owner can edit the description on a shared link', async ({ page, data, app }) => {
    const asset = factory.asset();
    const link = factory.sharedLink({ type: SharedLinkType.Individual, assets: [asset, factory.asset()] });
    data.addSharedLinks(link);
    await page.goto(`${Route.viewSharedLink({ key: link.key })}/photos/${asset.id}`);
    await app.viewer.waitForAsset(asset);

    await app.viewer.infoButton.click();
    await expect(app.viewer.description).toBeVisible();
    await expect(app.viewer.description).toBeEnabled();
  });
});
