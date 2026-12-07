import { panoramaThumbnailManager } from '#lib/managers/panorama-thumbnail-manager.svelte.ts';
import { expect, it } from 'vitest';

/** @returns 完整2:1合成纹理的数据URL，不发网络请求或读取用户照片。 */
function texture(): string {
  const canvas = document.createElement('canvas');
  canvas.width = 128;
  canvas.height = 64;
  canvas.getContext('2d')!.fillRect(0, 0, 128, 64);
  return canvas.toDataURL('image/png');
}

/** 重复卡片共享同一个在途任务；账号间不共享任务，输出是真实可解码的静态WebP。 */
it('deduplicates in-flight rendering within each account scope', async () => {
  const url = texture();
  const first = panoramaThumbnailManager.get(url, 'first-user');
  const duplicate = panoramaThumbnailManager.get(url, 'first-user');
  const otherAccount = panoramaThumbnailManager.get(url, 'other-user');
  expect(duplicate).toBe(first);
  expect(otherAccount).not.toBe(first);
  const [result] = await Promise.all([first, otherAccount]);
  expect(result.startsWith('data:image/webp;base64,')).toBe(true);
  expect(await panoramaThumbnailManager.get(url, 'first-user')).toBe(result);
});

/** 快速滚动最多接受64项增强任务；第65项立即回退，其余任务正常完成，不无限积压。 */
it('bounds pending rendering during rapid viewport changes', async () => {
  const url = texture();
  const results = await Promise.allSettled(
    Array.from({ length: 65 }, (_, index) => panoramaThumbnailManager.get(url + '#' + index, 'queue-user')),
  );
  expect(results.filter((result) => result.status === 'fulfilled')).toHaveLength(64);
  const failed = results.filter((result) => result.status === 'rejected');
  expect(failed).toHaveLength(1);
  expect(failed[0].reason.message).toBe('Panorama thumbnail queue is full');
});
