import type { FocusPoint, FocusRegion, PhotoExif } from '#lib/utils/photo-review.ts';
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
  overlay = $state.raw<{
    key: string;
    region?: FocusRegion;
    points?: FocusPoint[];
    mask?: ImageData;
    label?: string;
  }>();
}
