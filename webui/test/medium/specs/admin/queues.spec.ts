import { Route } from '#lib/route.ts';
import { expect, test } from '#test/medium/fixtures.ts';
import { QueueName } from '@immich/sdk';

test('shows the pipeline first and keeps controls in a closable inspector', async ({ page, api }) => {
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
          waiting: 13,
          paused: 13,
          failed: name === QueueName.Ocr ? 4 : 0,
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
                pipeline: { thumbnailGeneration: { completed: 640, total: 1000 } },
              }
            : undefined,
      })),
    }),
  });
  await page.route('**/api/admin/fork/*', (route) => {
    const name = route.request().url().split('/').at(-1);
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
                completed: 98,
                skipped: 0,
                failed: 0,
                frozen: 98,
              },
    });
  });
  await page.goto(Route.queues());
  const canvas = page.getByRole('region', { name: 'pipeline.canvas' });
  await expect(canvas.getByRole('button')).toHaveCount(12);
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
  await expect(panel).toContainText('pipeline.global_controls');
  await panel.getByRole('button', { name: 'pipeline.date', exact: true }).click();
  await expect(panel).toContainText('pipeline.date_actions.retry');
  await panel.getByRole('button', { name: 'close', exact: true }).click();
  await expect(panel).toHaveCount(0);
  expect(await node.boundingBox()).toEqual(initial);
  await page.getByText('pipeline.maintenance').click();
  await expect(page.getByText('content_inventory.title')).toBeVisible();
});
