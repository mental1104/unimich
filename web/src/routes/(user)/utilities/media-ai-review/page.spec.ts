import { authManager } from '#lib/managers/auth-manager.svelte.ts';
import { takeMediaReviewDraft } from '#lib/utils/media-review-draft.ts';
import { test } from '#test/unit/fixtures.ts';
import { expect, vi } from 'vitest';
import { page } from 'vitest/browser';
import Page from './+page.svelte';
import { load } from './+page.ts';

const base = '/api/fork/media-ai-review';
const route = '/utilities/media-ai-review';
const one = '005c7f12-1238-4567-9173-000000000001';
const two = '005c7f12-1238-4567-9173-000000000002';
const capturedAt = '2026-11-17T08:45:00Z';

/** 用真实浏览器走翻页、快照换版、详情按需读取和交给照片助手的链路。 */
test('opens paged reviews with their original and passes evidence to a manual follow-up', async ({
  render,
  router,
}) => {
  const generalFetch = fetch;
  const queries: { path: string; query: Record<string, string>; method: string }[] = [];
  const dimension = {
    score: 3,
    reason: 'Balance the foreground.',
    evidence: ['The foreground frames the subject.'],
    issues: [],
    suggestions: [],
  };
  let current = 'new';
  /** @param input 浏览器请求。@param init 配置。@returns 专用 Fork 替身，其他端点交给仓库夹具。 */
  const fetchMock = vi.spyOn(globalThis, 'fetch').mockImplementation(async (input, init) => {
    const request = new Request(input, init);
    const url = new URL(request.url);
    if (!url.pathname.startsWith(base)) return generalFetch(input, init);
    queries.push({ path: url.pathname, query: Object.fromEntries(url.searchParams), method: request.method });
    if (url.pathname === base + '/available') return Response.json({ available: false });
    if (url.pathname === base + '/catalog/photo/' + one) {
      return Response.json({
        kind: 'review',
        profile: 'photo',
        id: one,
        summary: 'Latest photo',
        result: {
          observations: ['Visible scene'],
          inferences: ['Inferred light direction'],
          technical: dimension,
          aesthetic: dimension,
          keeper: dimension,
          focus: dimension,
          composition: dimension,
          exposure: dimension,
          lightColor: dimension,
          editing: { crop: 'Crop from the right.', localAdjustments: [] },
        },
      });
    }
    const before = url.searchParams.get('before');
    if (before && current === 'new') {
      current = 'updated';
      return new Response(null, { status: 409 });
    }
    const id = before ? two : one;
    const summary = before ? 'Earlier photo' : 'Latest photo';
    return Response.json({
      capturedAt,
      revision: current,
      scoreSorting: true,
      nextBefore: before ? null : 8,
      items: [{ id, at: capturedAt, summary, keeper: 3, aesthetic: 5 }],
    });
  });
  try {
    await router.goto(route);
    await render(Page, load);
    await expect.element(page.getByRole('button', { name: /Latest photo/u })).toBeVisible();
    expect(queries.some(({ path }) => path.endsWith(one))).toBe(false);
    await page.getByRole('button', { name: 'next', exact: true }).click();
    await expect.element(page.getByRole('alert')).toHaveTextContent('media_ai_catalog.changed');
    await page.getByRole('button', { name: 'refresh', exact: true }).click();
    await expect.element(page.getByRole('button', { name: /Latest photo/u })).toBeVisible();
    await page.getByRole('button', { name: 'next', exact: true }).click();
    await expect.element(page.getByRole('button', { name: /Earlier photo/u })).toBeVisible();
    await page.getByRole('button', { name: 'previous', exact: true }).click();
    await page.getByRole('combobox', { name: 'filter', exact: true }).selectOptions('soft_focus');
    await page.getByRole('button', { name: 'next', exact: true }).click();
    await expect.element(page.getByRole('button', { name: /Earlier photo/u })).toBeVisible();
    await page.getByRole('combobox', { name: 'media_ai_catalog.sort', exact: true }).selectOptions('aesthetic');
    await page.getByRole('button', { name: /Latest photo/u }).click();
    await expect
      .element(page.getByRole('link', { name: 'media_ai_catalog.open_asset' }))
      .toHaveAttribute('href', '/photos/' + one);
    expect(queries).toContainEqual({ path: base + '/catalog/photo', query: { filter: 'soft_focus' }, method: 'GET' });
    expect(queries).toContainEqual({
      path: base + '/catalog/photo',
      query: { filter: 'soft_focus', sort: 'aesthetic' },
      method: 'GET',
    });
    expect(queries).toContainEqual({
      path: base + '/catalog/photo/' + one,
      query: { revision: 'updated' },
      method: 'GET',
    });
    await page.getByRole('button', { name: 'media_ai_catalog.ask' }).click();
    expect(router.url.pathname).toBe('/photos/' + one);
    expect(router.url.searchParams.get('review')).toBe('ask');
    expect(takeMediaReviewDraft(authManager.user.id, one, 'ask')).toBe(dimension.reason);
    expect(queries.every(({ method }) => method === 'GET')).toBe(true);
  } finally {
    fetchMock.mockRestore();
  }
});
