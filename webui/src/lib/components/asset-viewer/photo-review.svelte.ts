import { estimateFocusPoints, projectRegion, type PhotoExif } from '#lib/utils/photo-review.ts';
import { AssetTypeEnum, type AssetResponseDto } from '@immich/sdk';
import type { ZoomImageWheelState } from '@zoom-image/core';

export type ReviewFrame = {
  key: string;
  width: number;
  height: number;
  containerWidth: number;
  containerHeight: number;
};

// 每个查看器独立持有。翻片保留偏好和参考，离开查看器后不持久化照片信息。
export class PhotoReviewSession {
  // 手势、快捷键和翻片都会替换 zoomState 对象，即使用户再次缩放到相同倍数也不复用。
  focusZoomState?: ZoomImageWheelState;
  showFocus = $state(true);
  showSubject = $state(false);
  rgb = $state(false);
  expanded = $state(false);
  reference = $state.raw<{ id: string; checksum: string; ownerId: string; name: string; exif: PhotoExif }>();
  frame = $state.raw<ReviewFrame>();
  mask = $state.raw<{ key: string; image: ImageData; label?: string }>();

  private readonly getAsset: () => AssetResponseDto;
  private readonly getExif: () => PhotoExif | undefined;

  constructor(getAsset: () => AssetResponseDto, getExif: () => PhotoExif | undefined) {
    this.getAsset = getAsset;
    this.getExif = getExif;
  }

  // 画框跟随正在显示的照片。侧栏只是控制入口之一，关闭时不销毁焦点和用户的开关选择。
  readonly focus = $derived.by(() => {
    const asset = this.getAsset();
    const exif = asset.type === AssetTypeEnum.Image ? this.getExif() : undefined;
    const key = photoReviewKey(asset);
    const frame = exif && !asset.isEdited && this.frame?.key === key ? this.frame : undefined;
    const regions = Array.isArray(exif?.capture?.regions) ? exif.capture.regions : [];
    const target = regions.find((r) => r.kind === 'af_box') ?? regions.find((r) => r.kind === 'subject');
    const subject = target?.kind === 'subject';
    const codes = regions.filter((r) => r.kind === 'af_point' && r.pointCode).map((r) => r.pointCode);
    const region = frame && target ? projectRegion(target, exif?.orientation, frame) : undefined;
    const points = exif && frame && !target && codes.length > 0 ? estimateFocusPoints(exif, frame) : [];
    return { frame, target, subject, codes, region, points };
  });

  resetDetails() {
    this.reference = undefined;
    this.mask = undefined;
    this.focusZoomState = undefined;
    this.rgb = false;
    this.expanded = false;
    this.showSubject = false;
  }
}

export function photoReviewKey(asset: AssetResponseDto) {
  return [asset.id, asset.checksum, asset.thumbhash].join(':');
}
