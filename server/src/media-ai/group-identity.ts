import { createHash } from 'node:crypto';
import type { GroupKind } from 'src/media-ai/contract.js';

/** 标记含目录无法直接识别的物理原片的精确重复组。 */
export const legacyExactSource = 'legacy_original_bytes';

/**
@param ownerId 组的资产所有者。
@param kind 候选关系类型。
@param key 不随成员排序变化的候选键；文件级重复使用原片内容 SHA-1。
@returns 稳定的 PostgreSQL UUID，重新比较时保留成员的人为决定。
*/
export function mediaAiGroupId(ownerId: string, kind: GroupKind, key: string): string {
  const hex = createHash('sha256')
    .update(JSON.stringify([ownerId, kind, key]))
    .digest('hex');
  return [hex.slice(0, 8), hex.slice(8, 12), '8' + hex.slice(13, 16), 'a' + hex.slice(17, 20), hex.slice(20, 32)].join(
    '-',
  );
}
