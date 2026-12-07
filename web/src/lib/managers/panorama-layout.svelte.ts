import { isPanoramaImage } from '#lib/components/asset-viewer/x5/x5-jpg.ts';
import { ProjectionType } from '#lib/constants.ts';
import { authManager } from '#lib/managers/auth-manager.svelte.ts';
import { eventManager } from '#lib/managers/event-manager.svelte.ts';
import type { TimelineAsset } from '#lib/managers/timeline-manager/types.ts';
import { AssetTypeEnum, type AssetResponseDto } from '@immich/sdk';
import { SvelteMap, SvelteSet } from 'svelte/reactivity';

const recognized = new SvelteMap<string, ReadonlySet<string>>();

/** 发布当前账号已核实的全景集合，触发图库重新排版；不修改照片原始比例或服务端元数据。
@param userId 发起查询的账号，迟到结果不会被其他账号采用。
@param ids 已通过投影或X5规格检查的照片ID；普通2:1照片不在其中。
@returns 无返回值；相同集合不重复通知时间线。 */
export function registerPanoramaLayoutIds(userId: string, ids: readonly string[]): void {
  const previous = recognized.get(userId);
  if (previous?.size === ids.length && ids.every((id) => previous.has(id))) return;
  recognized.set(userId, new SvelteSet(ids));
  eventManager.emit('PanoramaThumbnailLayout', userId);
}

/** 为球形预览提供独立的显示比例，原始2:1比例仍用于纹理识别和照片查看器。
@param asset 时间线精简资产或完整资产DTO，不修改传入对象。
@param ratio 上游计算的原始宽高比，非完整全景保持原值。
@returns 已确认球形缩略图返回1；普通照片、视频和未确认候选返回原比例。 */
export function getPanoramaDisplayRatio(asset: TimelineAsset | AssetResponseDto, ratio: number): number {
  const timeline = 'ratio' in asset;
  const image = timeline ? asset.isImage : asset.type === AssetTypeEnum.Image;
  const projection = timeline ? asset.projectionType : asset.exifInfo?.projectionType;
  if (!image || asset.duration || Math.abs(ratio - 2) >= 0.02) return ratio;
  if (projection) return projection === ProjectionType.EQUIRECTANGULAR ? 1 : ratio;
  if (!authManager.isSharedLink && !timeline && isPanoramaImage(asset)) return 1;
  if (!authManager.isSharedLink && authManager.authenticated && recognized.get(authManager.user.id)?.has(asset.id)) {
    return 1;
  }
  return ratio;
}
