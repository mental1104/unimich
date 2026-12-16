import assert from 'node:assert/strict';
import { test } from 'node:test';
import type { Photo } from './catalog.ts';
import { emptyJob, progress, units } from './work.ts';

const photos = ['P2', 'P2', 'P7', 'P7', 'P8'].map((key, index) => ({ key, id: String(index), balance: 0 }) as Photo);
await test('相簿内选片按组，复盘按照片，其他相簿和无候选单张不计入选片', () => {
  assert.equal(units(photos, 1, 0).length, 2);
  assert.equal(units(photos, 1, 1).length, 4);
  assert.equal(units(photos, 2, 0).length, 0);
  assert.equal(units(photos, 2, 1).length, 1);
});
await test('选片或跳过全部组后仍需手动收尾，重开保留结果，空相簿不能完成', () => {
  const job = emptyJob();
  const items = units(photos, 1, 0);
  assert.equal(progress(items, job).status, '未开始');
  job.results['0'] = '1';
  assert.equal(progress(items, job).pending[0][0].id, '2');
  job.results['2'] = 'skip';
  assert.equal(progress(items, job).status, '待收尾');
  job.closed = true;
  assert.equal(progress(items, job).closed, true);
  assert.equal(progress([], job).closed, false);
  job.closed = false;
  assert.equal(progress(items, job).done, 2);
  assert.equal(progress(units(photos, 1, 1), emptyJob()).done, 0);
});
