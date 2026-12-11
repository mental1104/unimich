import { test } from '#test/unit/fixtures.ts';
import { afterEach, expect, vi } from 'vitest';
import { page } from 'vitest/browser';
import Page from './+page.svelte';
import { load } from './+page.ts';

/** 原片替换必须经过确认，并发送用户实际读取的版本；普通入栈入口保持独立。 */
test('confirms an original replacement with the observed revision', async ({ router, render, settle }) => {
  const original = fetch;
  const calls: { path: string; body: unknown }[] = [];
  let revision = 7;
  const edit = {
    id: '00000000-0000-4000-8000-000000000002',
    parentId: null,
    kind: 'upload',
    editor: 'other',
    filename: 'synthetic.png',
    note: '',
    state: 'pending',
    analyzing: false,
    createdAt: '2026-01-01T00:00:00Z',
    committedAt: null,
  };
  vi.spyOn(globalThis, 'fetch').mockImplementation(async (input, init) => {
    const request = new Request(input, init);
    const path = new URL(request.url).pathname;
    if (!path.startsWith('/api/fork/photo-edit-advice')) return original(input, init);
    if (path.endsWith('/apply-original')) {
      calls.push({ path, body: await request.json() });
      revision++;
      return Response.json(edit, { status: 201 });
    }
    if (path.endsWith('/content-revision'))
      return Response.json({ revision, sourceVersion: 'synthetic-source-version' });
    if (path.endsWith('/assets/00000000-0000-4000-8000-000000000001'))
      return Response.json({
        assetId: '00000000-0000-4000-8000-000000000001',
        assetName: 'synthetic.png',
        versions: [edit],
      });
    return Response.json({ enabled: true, analysisEnabled: false, projects: [] });
  });
  await router.goto('/photo-edit-advice?assetId=00000000-0000-4000-8000-000000000001');
  await render(Page, load);
  await settle();
  await page.getByRole('button', { name: 'photo_edit_apply_original', exact: true }).click();
  expect(calls).toHaveLength(0);
  await expect.element(page.getByText('photo_edit_apply_original_confirm', { exact: true })).toBeVisible();
  await page.getByRole('button', { name: 'confirm', exact: true }).click();
  await vi.waitFor(() => expect(calls).toHaveLength(1));
  expect(calls[0].body).toEqual({
    expectedRevision: 7,
    operationId: expect.any(String),
    sourceVersion: 'synthetic-source-version',
  });
  expect(calls[0].path).toContain(`/versions/${edit.id}/apply-original`);
});

afterEach(() => vi.restoreAllMocks());
