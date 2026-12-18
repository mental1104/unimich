import { Route } from '#lib/route.ts';
import { expect, test } from '#test/medium/fixtures.ts';
import { QueueName } from '@immich/sdk';

test.beforeEach(async ({ page }) => {
  await page.route('**/api/fork/active-files?*', (route) =>
    route.fulfill({ json: { files: [], unresolved: 0, truncated: false } }),
  );
});

test('shows the pipeline first and keeps controls in a closable inspector', async ({ page, api }) => {
  await page.route('**/api/queues/*', (route) => route.fulfill({ json: {} }));
  await page.setViewportSize({ width: 1440, height: 960 });
  api.on({
    getForkLocalizedNames: () => ({ json: [] }),
    getQueues: () => ({
      json: Object.values(QueueName).map((name) => ({
        name,
        isPaused: false,
        statistics: {
          active: name === QueueName.MetadataExtraction ? 3 : 0,
          completed: 872,
          waiting: [QueueName.Library, QueueName.ThumbnailGeneration, QueueName.Sidecar].includes(name) ? 0 : 13,
          paused: name === QueueName.MetadataExtraction ? 13 : 0,
          failed: name === QueueName.Library ? 3 : 0,
          delayed: 0,
        },
        metadataProgress:
          name === QueueName.MetadataExtraction
            ? {
                total: 1000,
                completed: 750,
                running: 3,
                queued: 13,
                failed: 0,
                notStarted: 234,
                skipped: 0,
                pipeline: {
                  library: { completed: 1000, total: 1000 },
                  facialRecognition: {
                    completed: 80,
                    assigned: 65,
                    total: 100,
                    notStarted: 15,
                    queued: 3,
                    failed: 2,
                    unit: 'faces',
                  },
                  thumbnailGeneration: { completed: 640, total: 1000, blocked: 360 },
                },
              }
            : undefined,
      })),
    }),
  });
  let analyzed = 30;
  await page.route('**/api/admin/fork/*', (route) => {
    const name = route.request().url().split('/').at(-1);
    if (name === 'video-speech')
      return route.fulfill({
        json: {
          generatedAt: new Date().toISOString(),
          total: 100,
          subtitles: 11,
          noAudio: 2,
          noSpeech: 5,
          uncertain: 1,
          nas: 7,
          gpu: 74,
          failed: 0,
          running: false,
        },
      });
    if (name === 'photography-progress')
      return route.fulfill({
        json: {
          available: true,
          phase: 'running',
          device: 'mac',
          generatedAt: new Date().toISOString(),
          total: 80,
          completed: analyzed,
          deferred: 3,
          failed: 2,
          batchSize: 10,
          batchDone: analyzed - 25,
        },
      });
    if (name === 'scene-progress')
      return route.fulfill({
        json: {
          available: true,
          phase: 'incremental',
          candidates: 120,
          successful: 95,
          failed: 2,
          published: 66,
          generatedAt: new Date().toISOString(),
        },
      });
    expect(route.request().method()).toBe('GET');
    return route.fulfill({
      json:
        name === 'content-inventory'
          ? { total: 100, ready: 55, pending: 45, failed: 0, offline: 0, failures: [], queue: { counts: {}, jobs: [] } }
          : name === 'pipeline'
            ? { enabled: false }
            : {
                enabled: true,
                total: 100,
                ready: 75,
                pending: 25,
                state: 'idle',
                queued: 2,
                running: 0,
                completed: 78,
                written: 70,
                videoExisting: 20,
                videoProcessed: 20,
                videoMissing: 0,
                videoFailed: 0,
                existing: 0,
                videos: 25,
                videoDates: 25,
                skipped: 20,
                failed: 0,
                frozen: 78,
              },
    });
  });
  await page.goto(Route.photos());
  const shortcut = page.getByRole('navigation', { name: 'primary' }).getByRole('link', { name: 'admin.queues' });
  await expect(shortcut).toHaveAttribute('href', Route.queues());
  await shortcut.click();
  await expect(page).toHaveURL(Route.queues());
  await expect(shortcut).toHaveAttribute('aria-current', 'page');
  const canvas = page.getByRole('region', { name: 'pipeline.canvas' });
  await expect(canvas.locator('button[aria-pressed]')).toHaveCount(19);
  const speech = canvas.getByRole('button', { name: /videoSpeech.node/ });
  await expect(speech).toContainText('19 / 100');
  await speech.click();
  const speechPanel = page.getByRole('complementary', { name: 'videoSpeech.node' });
  await expect(speechPanel).toContainText('videoSpeech.gpu');
  await expect(speechPanel).toContainText('74');
  await expect(speechPanel).toContainText('11');
  await speechPanel.getByRole('button', { name: 'close' }).click();
  const photo = canvas.getByRole('button', { name: /photography_ui.node/ });
  await expect(photo).toContainText('30 / 80');
  await photo.click();
  const panelPhoto = page.getByRole('complementary', { name: 'photography_ui.node' });
  await expect(panelPhoto).toContainText('Mac mini');
  await expect(panelPhoto).toContainText('5 / 10');
  await expect(panelPhoto).toContainText('48');
  analyzed++;
  await expect(panelPhoto).toContainText('6 / 10');
  await expect(photo).toContainText('31 / 80');
  await expect(panelPhoto.getByRole('spinbutton')).toHaveCount(0);
  await panelPhoto.getByRole('button', { name: 'close' }).click();
  const scenes = canvas.getByRole('button', { name: /scene_ui.node/ });
  await expect(scenes).toContainText('95 / 120');
  await scenes.click();
  const scenePanel = page.getByRole('complementary', { name: 'scene_ui.node' });
  await expect(scenePanel).toContainText('23');
  await expect(scenePanel).toContainText('66');
  await expect(scenePanel.getByRole('spinbutton')).toHaveCount(0);
  await scenePanel.getByRole('button', { name: 'close' }).click();
  for (const name of ['face', 'duplicate', 'fingerprint']) {
    const info = canvas.getByRole('button', { name: `pipeline.${name}_scope_label` });
    const description = page.getByText(`pipeline.${name}_scope`, { exact: true });
    await info.hover();
    await expect(description).toBeVisible();
    await page.mouse.move(0, 0);
    await expect(description).toBeHidden();
    await info.focus();
    await page.keyboard.press('Shift+Tab');
    await page.keyboard.press('Tab');
    await expect(info).toBeFocused();
    await expect(description).toBeVisible();
    await page.keyboard.press('Escape');
    await expect(description).toBeHidden();
    await info.click();
    await expect(description).toBeVisible();
    await page.keyboard.press('Escape');
    await expect(description).toBeHidden();
  }
  await canvas.getByRole('button', { name: /pipeline.faces / }).click();
  const facePanel = page.getByRole('complementary');
  await expect(facePanel).toContainText('pipeline.faces_count');
  await expect(facePanel).toContainText('pipeline.face_results');
  await expect(facePanel).toContainText('pipeline.face_pending');
  await page.keyboard.press('Escape');
  const date = canvas.getByRole('button', { name: /pipeline.date / });
  await expect(date).toContainText('90 / 100');
  await page.getByRole('button', { name: 'pipeline.percent', exact: true }).click();
  await expect(date).toContainText('90%');
  await expect(date.locator('progress')).toHaveCount(1);
  expect(await date.evaluate((el) => el.scrollHeight <= el.clientHeight)).toBe(true);
  await expect(canvas.getByText('55%', { exact: true })).toBeVisible();
  await page.getByRole('button', { name: 'pipeline.quantity', exact: true }).click();
  await expect(date).toContainText('90 / 100');
  const mobile = canvas.getByRole('button', { name: /pipeline.mobile / });
  api.emit('MobileDevicesV1', [
    { model: 'iPhone16,1', system: 'iOS 27.2', version: '1.0', state: 'background', lastSeen: '2026-12-12T11:00:00Z' },
  ]);
  await expect(mobile).toContainText('pipeline.online');
  await expect(mobile).toHaveClass(/border-emerald-600/);
  await mobile.click();
  const mobilePanel = page.getByRole('complementary', { name: 'pipeline.mobile' });
  await expect(mobilePanel).toContainText('iPhone16,1');
  await expect(mobilePanel).toContainText('pipeline.no_upload_list');
  await expect(mobilePanel).toContainText('pipeline.background');
  api.emit('MobileDevicesV1', []);
  await expect(mobilePanel).not.toContainText('iPhone16,1');
  await expect(mobile).toContainText('pipeline.offline');
  await expect(mobile).not.toHaveClass(/border-emerald-600/);
  await page.keyboard.press('Escape');
  const ingestNode = canvas.getByRole('button', { name: /pipeline.ingest / });
  await expect(ingestNode).toContainText('completed');
  await expect(ingestNode.getByText('✅')).toBeVisible();
  await expect(canvas.getByText('✅')).toHaveCount(1);
  await ingestNode.hover();
  const border = await ingestNode.evaluate((element) => getComputedStyle(element).borderColor);
  await ingestNode.click();
  await expect(page.getByText('pipeline.active_empty')).toBeVisible();
  const sources = ['first', 'external', 'internal', 'watch', 'scan'];
  await page.route('**/api/fork/active-files?node=library', (route) =>
    route.fulfill({
      json: {
        files: sources.map((source) => ({ name: source + '.png', batch: true, source })),
        unresolved: 0,
        truncated: false,
      },
    }),
  );
  const active = page.getByRole('region', { name: 'pipeline.active_files' });
  await active.getByRole('button', { name: 'refresh' }).click();
  for (const source of sources) {
    await expect(active.getByRole('listitem').filter({ hasText: source + '.png' })).toContainText(
      'pipeline.active_' + source,
    );
  }
  await expect(ingestNode).toHaveCSS('border-color', border);
  await expect(ingestNode.getByText('✅')).toBeVisible();
  await page.keyboard.press('Escape');
  await expect(ingestNode).not.toContainText('pipeline.retained_failed');
  await expect(canvas.getByRole('button', { name: /pipeline.blocked 360/ })).toBeVisible();
  for (const source of ['scan', 'watch', 'mobile', 'web']) {
    await canvas.getByRole('button', { name: new RegExp('pipeline.' + source + ' ') }).click();
    const details = page.getByRole('complementary', { name: 'pipeline.' + source });
    await expect(details).toContainText('pipeline.hint.' + source);
    await expect(details.getByRole('button', { name: 'pipeline.ingest' })).toBeVisible();
    await expect(details).not.toContainText('pipeline.global_controls');
    await details.getByRole('button', { name: 'pipeline.ingest' }).click();
    const ingest = page.getByRole('complementary', { name: 'pipeline.ingest' });
    await expect(ingest).toContainText('pipeline.global_controls');
    await ingest.getByRole('button', { name: 'close', exact: true }).click();
  }
  const node = canvas.getByRole('button', { name: /metadata_extraction_job/ });
  await expect(node).toContainText('13');
  await expect(node).not.toContainText('26');
  const initial = await node.boundingBox();
  const bounds = (await canvas.boundingBox())!;
  await page.mouse.move(bounds.x + 12, bounds.y + 12);
  await page.mouse.down();
  await page.mouse.move(bounds.x + 52, bounds.y + 32);
  await page.mouse.up();
  expect((await node.boundingBox())!.x).toBeCloseTo(initial!.x + 40);
  await page.getByRole('button', { name: 'pipeline.layout' }).click();
  await page.getByRole('button', { name: 'pipeline.fit' }).click();
  await page.getByRole('button', { name: 'pipeline.reset' }).click();
  await page.getByRole('button', { name: 'pipeline.zoom_in' }).click();
  expect((await node.boundingBox())!.width).toBeGreaterThan(initial!.width);
  await page.getByRole('button', { name: 'pipeline.reset' }).click();
  await node.click();
  const panel = page.locator('aside').filter({ hasText: 'pipeline.up' });
  await expect(panel).toContainText('pipeline.down');
  await expect(panel.getByRole('button', { name: 'discover', exact: true })).toBeVisible();
  await expect(panel.getByRole('button', { name: 'sync', exact: true })).toBeVisible();
  await expect(panel.getByRole('button', { name: 'pause', exact: true })).toBeVisible();
  await expect(panel).toContainText('pipeline.global_controls');
  await panel.getByRole('button', { name: 'pipeline.date', exact: true }).click();
  await expect(panel).toContainText('pipeline.date_video_title');
  await expect(panel.locator('progress')).toHaveCount(0);
  await expect(panel).toContainText('pipeline.date_actions.retry');
  await panel.getByRole('button', { name: 'close', exact: true }).click();
  await expect(panel).toHaveCount(0);
  expect(await node.boundingBox()).toEqual(initial);
  const fingerprints = canvas.getByRole('button', { name: /content_inventory.node/ });
  await expect(fingerprints).toContainText('55 / 100');
  const verified = fingerprints.getByRole('progressbar', { name: 'content_inventory.index' });
  await expect(verified).toHaveAttribute('value', '55');
  await expect(verified).toHaveAttribute('max', '100');
  await expect(fingerprints.getByRole('progressbar')).toHaveCount(1);
  await fingerprints.click();
  await expect(panel.getByRole('button', { name: 'pipeline.date' })).toBeVisible();
  await expect(panel.getByRole('progressbar')).toHaveCount(1);
  await expect(panel.getByText('iphone_backup.title', { exact: true })).toHaveCount(0);
  await expect(panel.getByText('content_inventory.title')).toBeVisible();
  expect(await panel.evaluate((element) => element.scrollWidth <= element.clientWidth)).toBe(true);
  await panel.getByRole('button', { name: 'close', exact: true }).click();
  await page.getByText('pipeline.maintenance').click();
  await expect(page.getByText('content_inventory.title')).toHaveCount(0);
});

test('opens the canvas and inspector while queue statistics are pending', async ({ page, api, logger }) => {
  api.on({ getForkLocalizedNames: () => ({ json: [] }) });
  const single: string[] = [];
  await page.route('**/api/queues/*', (route) => {
    const name = route.request().url().split('/').at(-1)!;
    single.push(name);
    return route.fulfill({
      json: {
        name,
        isPaused: false,
        statistics: { active: 3, waiting: 87, paused: 0, delayed: 0, completed: 42, failed: 1 },
      },
    });
  });
  let requests = 0;
  let release!: () => void;
  const pending = new Promise<void>((resolve) => {
    release = resolve;
  });
  await page.route('**/api/queues', async (route) => {
    requests++;
    await pending;
    await route.fulfill({
      json: [
        {
          name: QueueName.MetadataExtraction,
          isPaused: false,
          metadataProgress: {
            completed: 458,
            running: 2,
            queued: 18,
            skipped: 0,
            notStarted: 121,
            failed: 1,
            total: 600,
            pipeline: { thumbnailGeneration: { completed: 400, total: 600 } },
          },
          statistics: { active: 2, waiting: 18, paused: 0, delayed: 0, completed: 50, failed: 1 },
        },
      ],
    });
  });
  await page.route('**/api/admin/fork/*', (route) => route.fulfill({ json: { enabled: false, state: 'disabled' } }));
  await page.route('**/api/admin/fork/content-inventory', (route) =>
    route.fulfill({
      json: { total: 42, ready: 42, pending: 0, failed: 0, failures: [], queue: { counts: {}, jobs: [] } },
    }),
  );
  let polls = 0;
  await page.route('**/api/fork/active-files?node=metadataExtraction', (route) => {
    polls++;
    if (polls === 1)
      return route.fulfill({
        json: {
          files: [{ name: 'IMG_0123.NEF' }, { name: '海边.jpg', sidecar: true }],
          unresolved: 1,
          truncated: false,
        },
      });
    if (polls === 2) return route.fulfill({ status: 503 });
    return route.fulfill({ json: { files: [], unresolved: 0, truncated: false } });
  });
  try {
    await page.clock.install();
    await page.goto(Route.queues());
    const node = page.getByRole('button', { name: /metadata_extraction_job/ });
    const fingerprints = page.getByRole('button', { name: /content_inventory.node/ });
    await expect(fingerprints).toContainText('42 / 42');
    await expect(fingerprints).toHaveClass(/border-emerald-600/);
    await expect(fingerprints.getByRole('progressbar')).toHaveCount(1);
    await expect(node).toContainText('XMP');
    await expect(node).not.toContainText('pipeline.state.unknown');
    const thumbnail = page
      .getByRole('region', { name: 'pipeline.canvas' })
      .getByRole('button', { name: /thumbnail_generation_job/ });
    await expect(thumbnail).toContainText('87');
    await expect(page.getByRole('button', { name: /sidecar_job/ })).toHaveCount(0);
    await expect(node).toContainText('87');
    await expect.poll(() => single.length).toBe(9);
    expect(single).not.toContain(QueueName.MetadataExtraction);
    expect(new Set(single).size).toBe(9);
    await node.click();
    const panel = page.locator('aside').filter({ hasText: 'pipeline.up' });
    await expect(panel).toBeVisible();
    await expect(page.getByText('pipeline.coverage_loading')).toBeVisible();
    const list = panel.getByRole('region', { name: 'pipeline.active_files' });
    await expect(list.getByRole('listitem')).toHaveCount(2);
    await expect(list).toContainText('IMG_0123.NEF');
    await expect(list).toContainText('海边.jpg');
    await expect(list).toContainText('XMP');
    await expect(list).toContainText('pipeline.active_unresolved');
    await list.getByRole('button', { name: 'refresh' }).click();
    await expect(list).toContainText('pipeline.active_error');
    expect(logger.error).toHaveBeenCalledWith(/503/);
    await expect(list).not.toContainText('IMG_0123.NEF');
    await page.clock.fastForward(7000);
    await expect(list).toContainText('pipeline.active_empty');
    expect(requests).toBe(1);
    release();
    await expect(node).toContainText('18');
    await expect(node).not.toContainText('XMP');
    await expect(thumbnail).not.toContainText('87');
    await expect(panel).toContainText('18');
    await page.keyboard.press('Escape');
    await expect(panel).toHaveCount(0);
    const stopped = polls;
    await page.clock.fastForward(4000);
    expect(polls).toBe(stopped);
    await expect(node).toContainText('458 / 600');
    await page.route('**/api/queues', (route) => route.fulfill({ json: [] }));
    await page.reload();
    await expect(page.getByText('pipeline.previous')).toBeVisible();
    await expect(node).toContainText('458 / 600');
    await expect(node).not.toContainText('pipeline.retained');
    await expect(node).not.toContainText('✅');
    await expect(page.getByRole('button', { name: /thumbnail_generation_job/ })).toContainText('400 / 600');
    await node.click();
    await expect(panel.getByRole('button', { name: 'pause', exact: true })).toHaveCount(0);
  } finally {
    release();
  }
});

test('hides the queue shortcut and redirects direct visits for non-admins', async ({ page, api, data }) => {
  await page.setViewportSize({ width: 1440, height: 960 });
  api.on({
    getForkLocalizedNames: () => ({ json: [] }),
    getMyUser: () => ({ json: { ...data.user, isAdmin: false } }),
  });
  await page.goto(Route.photos());
  const sidebar = page.getByRole('navigation', { name: 'primary' });
  await expect(sidebar.getByRole('link', { name: 'photos', exact: true })).toBeVisible();
  await expect(sidebar.locator('a[href="' + Route.queues() + '"]')).toHaveCount(0);
  await page.goto(Route.queues());
  await expect(page).toHaveURL(Route.photos());
});

test('explains missing metadata even when no queue jobs remain', async ({ page, api }) => {
  api.on({ getForkLocalizedNames: () => ({ json: [] }) });
  await page.route('**/api/queues/*', (route) => route.fulfill({ json: {} }));
  await page.route('**/api/admin/fork/*', (route) => route.fulfill({ json: { enabled: false, state: 'disabled' } }));
  await page.route('**/api/queues', (route) =>
    route.fulfill({
      json: [
        {
          name: QueueName.MetadataExtraction,
          isPaused: false,
          statistics: { active: 0, waiting: 0, paused: 0, delayed: 0, completed: 0, failed: 0 },
          metadataProgress: {
            completed: 963,
            total: 1000,
            skipped: 35,
            queued: 2,
            running: 0,
            notStarted: 0,
            failed: 0,
            pipeline: {},
          },
        },
      ],
    }),
  );
  await page.goto(Route.queues());
  const node = page.getByRole('button', { name: /metadata_extraction_job/ });
  await expect(node).toHaveAccessibleName(/pipeline.incomplete 37 pipeline.state.idle/);
  await expect(node).toContainText('asset_skipped 35');
  await expect(node).toContainText('pipeline.recorded_queued 2');
  await expect(node).not.toContainText('pipeline.retained');
  await expect(node).not.toContainText('✅');
  await node.click();
  await expect(page.getByText('pipeline.ledger_hint')).toBeVisible();
});

test('previews photo pairs without writing until confirmation', async ({ page, api }) => {
  api.on({ getForkLocalizedNames: () => ({ json: [] }) });
  let writes = 0;
  await page.route('**/api/queues/*', (route) => route.fulfill({ json: {} }));
  await page.route('**/api/admin/fork/*', (route) => route.fulfill({ json: { enabled: false, state: 'disabled' } }));
  await page.route('**/api/queues', (route) =>
    route.fulfill({
      json: [
        {
          name: QueueName.MetadataExtraction,
          isPaused: false,
          statistics: { active: 0, waiting: 0, paused: 0, delayed: 0, completed: 0, failed: 0 },
          metadataProgress: {
            completed: 100,
            total: 100,
            skipped: 0,
            queued: 0,
            running: 0,
            notStarted: 0,
            failed: 0,
            pipeline: {
              nikonPairing: { completed: 22, total: 100, notStarted: 78, blocked: 0, failed: 0, running: 0, queued: 0 },
            },
          },
        },
        {
          name: QueueName.NikonPairing,
          isPaused: false,
          statistics: { active: 0, waiting: 0, paused: 0, delayed: 0, completed: 0, failed: 0 },
        },
      ],
    }),
  );
  await page.route('**/api/admin/fork/photo-pairs**', (route) => {
    if (route.request().method() === 'POST') {
      writes++;
      return route.fulfill({ status: 204 });
    }
    return route.fulfill({
      json: {
        checked: 100,
        paired: 2,
        candidates: writes ? 0 : 1,
        items: writes
          ? []
          : [
              {
                first: '11111111-1111-4111-8111-111111111111',
                second: '22222222-2222-4222-8222-222222222222',
                firstName: 'frame.dng',
                secondName: 'frame.jpg',
                reason: 'raw',
              },
            ],
      },
    });
  });
  await page.goto(Route.queues());
  const pairing = page.getByRole('button', { name: /raw_pairing_job/ });
  await expect(pairing).toContainText('pipeline.backfill 78');
  const scope = page.getByRole('button', { name: 'photo_pairs.scope_label' });
  await scope.hover();
  await expect(page.getByText('photo_pairs.coverage_scope', { exact: true })).toBeVisible();
  await page.mouse.move(0, 0);
  await expect(page.getByText('photo_pairs.coverage_scope', { exact: true })).toBeHidden();
  await pairing.focus();
  await page.keyboard.press('Tab');
  await expect(scope).toBeFocused();
  await expect(page.getByText('photo_pairs.coverage_scope', { exact: true })).toBeVisible();
  await page.keyboard.press('Escape');
  await expect(page.getByText('photo_pairs.coverage_scope', { exact: true })).toBeHidden();
  await pairing.click();
  await page.getByText('photo_pairs.preview').click();
  await expect(page.getByText('frame.dng')).toBeVisible();
  await page.getByText('photo_pairs.pair', { exact: true }).click();
  await expect(page.getByText('photo_pairs.confirm')).toBeVisible();
  expect(writes).toBe(0);
  await page.getByRole('button', { name: 'confirm', exact: true }).click();
  await expect(page.getByText('photo_pairs.empty')).toBeVisible();
  expect(writes).toBe(1);
});

test('keeps empty media out of failed thumbnail retries', async ({ page, api }) => {
  api.on({ getForkLocalizedNames: () => ({ json: [] }) });
  const jobs: string[][] = [];
  const statistics = { active: 0, waiting: 0, completed: 2311, failed: 1658, paused: 0, delayed: 0 };
  await page.route('**/api/queues/*', (route) =>
    route.fulfill({ json: { name: route.request().url().split('/').at(-1), statistics, isPaused: false } }),
  );
  await page.route('**/api/queues', (route) =>
    route.fulfill({
      json: [
        {
          name: QueueName.MetadataExtraction,
          isPaused: false,
          statistics,
          metadataProgress: {
            total: 3,
            completed: 3,
            failed: 0,
            running: 0,
            queued: 0,
            skipped: 0,
            notStarted: 0,
            pipeline: {
              thumbnailGeneration: { total: 3, completed: 1, failed: 1, skipped: 1, blocked: 0, notStarted: 0 },
            },
          },
        },
        { name: QueueName.ThumbnailGeneration, isPaused: false, statistics },
      ],
    }),
  );
  await page.route('**/api/admin/fork/*', (route) => route.fulfill({ json: { enabled: false, state: 'disabled' } }));
  await page.route('**/api/fork/thumbnail-issues?*', (route) =>
    route.fulfill({
      json: [
        {
          id: 'failed',
          path: 'synthetic/image.jpg',
          status: 'failed',
          reason: 'JPEG decoding error',
          attempts: 2,
          last: null,
        },
        {
          id: 'empty',
          path: 'synthetic/video.mp4',
          status: 'skipped',
          reason: 'no-media-streams',
          attempts: 1,
          last: null,
        },
      ],
    }),
  );
  await page.route('**/api/fork/thumbnail-issues/retry', (route) => {
    jobs.push(route.request().postDataJSON().ids);
    return route.fulfill({ json: { accepted: 1 } });
  });
  await page.goto(Route.queues());
  const node = page
    .getByRole('region', { name: 'pipeline.canvas' })
    .getByRole('button', { name: /thumbnail_generation_job/ });
  await expect(node).toContainText('asset_skipped');
  await expect(node).not.toContainText('1,658');
  await node.click();
  const panel = page.getByRole('complementary');
  await expect(panel).toContainText('pipeline.no_streams');
  await panel.getByRole('button', { name: /pipeline.retry_page/ }).click();
  await expect.poll(() => jobs).toEqual([['failed']]);
  await panel.getByRole('listitem').filter({ hasText: 'video.mp4' }).getByRole('button').click();
  await expect.poll(() => jobs).toEqual([['failed'], ['empty']]);
  await panel.getByText('pipeline.job_history').click();
  await expect(panel.getByText(/pipeline.retained_failed/)).toBeVisible();
});

test('reports empty videos on ingestion without offering destructive actions', async ({ page, api }) => {
  api.on({ getForkLocalizedNames: () => ({ json: [] }) });
  const statistics = { active: 0, waiting: 0, completed: 0, failed: 0, paused: 0, delayed: 0 };
  await page.route('**/api/queues/*', (route) =>
    route.fulfill({ json: { name: route.request().url().split('/').at(-1), statistics, isPaused: false } }),
  );
  await page.route('**/api/queues', (route) =>
    route.fulfill({
      json: [
        {
          name: QueueName.MetadataExtraction,
          isPaused: false,
          statistics,
          metadataProgress: {
            total: 2,
            completed: 2,
            failed: 0,
            running: 0,
            queued: 0,
            skipped: 0,
            notStarted: 0,
            pipeline: {
              library: { total: 2, completed: 1, failed: 1, blocked: 0, notStarted: 0 },
              thumbnailGeneration: { total: 2, completed: 1, skipped: 1, failed: 0, notStarted: 0 },
            },
          },
        },
        { name: QueueName.Library, isPaused: false, statistics },
        { name: QueueName.ThumbnailGeneration, isPaused: false, statistics },
      ],
    }),
  );
  await page.route('**/api/admin/fork/*', (route) => route.fulfill({ json: { enabled: false, state: 'disabled' } }));
  await page.route('**/api/fork/thumbnail-issues?*scope=ingest', (route) =>
    route.fulfill({
      json: [
        {
          id: 'sample',
          path: 'synthetic/empty.mp4',
          status: 'skipped',
          reason: 'no-media-streams',
          attempts: 0,
          last: null,
        },
      ],
    }),
  );
  await page.goto(Route.queues());
  const canvas = page.getByRole('region', { name: 'pipeline.canvas' });
  const node = canvas.getByRole('button', { name: /pipeline.ingest / });
  await expect(node).toContainText('pipeline.ingest_error 1');
  await expect(node).toContainText('1 / 2');
  await expect(canvas.getByRole('button', { name: /thumbnail_generation_job/ })).toContainText('asset_skipped');
  await node.click();
  const panel = page.getByRole('complementary', { name: 'pipeline.ingest' });
  await expect(panel).toContainText('synthetic/empty.mp4');
  await expect(panel).toContainText('pipeline.ingest_empty');
  await expect(panel.getByRole('listitem').filter({ hasText: 'synthetic/empty.mp4' }).getByRole('button')).toHaveCount(
    0,
  );
});

test('updates only the selected node concurrency and checks the persisted value', async ({ page, api }) => {
  api.on({ getForkLocalizedNames: () => ({ json: [] }) });
  await page.route('**/api/queues/*', (route) => route.fulfill({ json: {} }));
  await page.route('**/api/admin/fork/*', (route) => route.fulfill({ json: { enabled: false, state: 'disabled' } }));
  await page.route('**/api/queues', (route) =>
    route.fulfill({
      json: Object.values(QueueName).map((name) => ({
        name,
        isPaused: false,
        statistics: { active: 0, waiting: 0, paused: 0, delayed: 0, completed: 0, failed: 0 },
      })),
    }),
  );
  let job = {
    nikonPairing: { concurrency: 1 },
    metadataExtraction: { concurrency: 3 },
    sidecar: { concurrency: 2 },
    thumbnailGeneration: { concurrency: 6 },
    timelineDate: { concurrency: 4 },
  };
  let writes = 0;
  let verified = false;
  await page.route('**/api/admin/config', (route) => {
    if (route.request().method() === 'PUT') {
      job = route.request().postDataJSON().job;
      writes++;
    } else if (writes > 0) verified = true;
    return route.fulfill({ json: { job } });
  });
  await page.goto(Route.queues());
  const pairing = page.getByRole('button', { name: /raw_pairing_job/ });
  await pairing.click();
  const panel = page.getByRole('complementary');
  const input = panel.getByRole('spinbutton');
  const save = panel.getByRole('button', { name: 'save', exact: true });
  await expect(input).toHaveValue('1');
  await expect(save).toBeDisabled();
  for (const invalid of ['0', '1.5', '']) {
    await input.fill(invalid);
    await expect(save).toBeDisabled();
  }
  job.thumbnailGeneration.concurrency = 9;
  await input.fill('3');
  await save.click();
  await expect.poll(() => verified).toBe(true);
  await expect(page.getByText('settings_saved')).toBeVisible();
  expect(writes).toBe(1);
  expect(job.nikonPairing.concurrency).toBe(3);
  expect(job.thumbnailGeneration.concurrency).toBe(9);
  await page.keyboard.press('Escape');
  await pairing.click();
  await expect(input).toHaveValue('3');
  await page.keyboard.press('Escape');
  await page.getByRole('button', { name: /metadata_extraction_job/ }).click();
  await expect(input).toHaveCount(2);
  await expect(input.nth(1)).toHaveValue('2');
  await page.keyboard.press('Escape');
  await page.getByRole('button', { name: /pipeline.date / }).click();
  await input.fill('9');
  await expect(save).toBeDisabled();
  await input.fill('8');
  await save.click();
  await expect.poll(() => job.timelineDate.concurrency).toBe(8);
  await expect(save).toBeDisabled();
  await page.keyboard.press('Escape');
  await page.getByRole('button', { name: /machine_learning_facial_recognition/ }).click();
  await expect(input).toBeDisabled();
  await expect(save).toHaveCount(0);
});

test('keeps queue details in primary navigation and removes queues from administration', async ({ page, api }) => {
  // 同一 worker 复用页面，清除总览用例对单队列请求的通配拦截。
  await page.unroute('**/api/queues/*');
  await page.unroute('**/api/queues');
  const queue = {
    name: QueueName.MetadataExtraction,
    isPaused: false,
    statistics: { active: 0, completed: 0, waiting: 0, paused: 0, failed: 0, delayed: 0 },
  };
  api.on({
    getForkLocalizedNames: () => ({ json: [] }),
    getQueue: () => ({ json: queue }),
    getQueues: () => ({ json: [queue] }),
    getQueueJobs: () => ({ json: [] }),
  });
  await page.goto(Route.viewQueue(queue));
  const sidebar = page.getByRole('navigation', { name: 'primary' });
  await expect(sidebar.getByRole('link', { name: 'admin.queues' })).toHaveAttribute('aria-current', 'page');
  await page.goto(Route.users());
  await expect(page.getByRole('link', { name: 'settings', exact: true })).toBeVisible();
  await expect(page.getByRole('link', { name: 'admin.queues' })).toHaveCount(0);
});
