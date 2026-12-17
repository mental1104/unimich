import type { PortraitGuide } from '#lib/queries/framing.query.ts';
import { estimateFocusPoints, projectRegion, type PhotoExif } from '#lib/utils/photo-review.ts';
import { projectFocus, type Projection } from '#lib/utils/version-geometry.ts';
import { AssetTypeEnum, type AssetResponseDto } from '@immich/sdk';
import type { ZoomImageWheelState } from '@zoom-image/core';
import { exposureSeconds } from './composition-geometry.ts';

export type PortraitContext = { bucket?: string; key?: string; guide?: PortraitGuide };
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
  showThirds = $state(false);
  rgb = $state(false);
  expanded = $state(false);
  reference = $state.raw<{ id: string; checksum: string; ownerId: string; name: string; exif: PhotoExif }>();
  frame = $state.raw<ReviewFrame>();
  mask = $state.raw<{ key: string; image: ImageData; label?: string }>();

  private readonly getAsset: () => AssetResponseDto;
  private readonly getExif: () => PhotoExif | undefined;

  constructor(
    getAsset: () => AssetResponseDto,
    getExif: () => PhotoExif | undefined,
    readonly portrait?: PortraitContext,
    private readonly mapping: () => Projection | null | undefined = () => undefined,
  ) {
    this.showThirds = !!portrait;
    this.getAsset = getAsset;
    this.getExif = getExif;
  }

  get projection() {
    return this.mapping();
  }
  // 与摄影索引使用相同的拍摄参数，等当前照片的详情就绪再开放构图复盘。
  get hasCaptureExposure() {
    const exif = this.getExif();
    const aperture = exif?.fNumber ?? 0;
    return aperture > 0 && Number.isFinite(aperture) && exposureSeconds(exif?.exposureTime) !== undefined;
  }

  // 画框跟随正在显示的照片。侧栏只是控制入口之一，关闭时不销毁焦点和用户的开关选择。
  readonly focus = $derived.by(() => {
    const asset = this.getAsset();
    const exif = asset.type === AssetTypeEnum.Image ? this.getExif() : undefined;
    const key = photoReviewKey(asset);
    const frame = exif && (!asset.isEdited || this.projection) && this.frame?.key === key ? this.frame : undefined;
    const mapped = frame && this.projection ? projectFocus(this.projection, frame) : undefined;
    if (mapped) {
      const targets = mapped.boxes.filter((box) => !box.subject);
      const subject = targets.length === 0 && mapped.boxes.find((box) => box.subject);
      if (subject) targets.push(subject);
      return {
        ...mapped,
        frame,
        hasTarget: targets.length > 0,
        subject: !!subject,
        codes: mapped.points.map((p) => p.code),
        boxes: targets,
      };
    }
    const regions = Array.isArray(exif?.capture?.regions) ? exif.capture.regions : [];
    // 相机可以同时记录多个对焦框。只有缺少相机框时才单独展示主体区域。
    const targets = regions.filter((r) => r.kind === 'af_box');
    const subject = targets.length === 0 && regions.find((r) => r.kind === 'subject');
    if (subject) targets.push(subject);
    const codes = regions.filter((r) => r.kind === 'af_point' && r.pointCode).map((r) => r.pointCode);
    const boxes = frame
      ? targets.map((r) => projectRegion(r, exif?.orientation, frame)).filter((r) => r !== undefined)
      : [];
    const hasTarget = targets.length > 0;
    const points = exif && frame && !hasTarget && codes.length > 0 ? estimateFocusPoints(exif, frame) : [];
    return { frame, hasTarget, subject: !!subject, codes, boxes, points, outside: 0, estimated: false };
  });

  readonly focusLabel = $derived(
    this.focus.subject
      ? 'photo_review.show_subject'
      : this.focus.points.length > 0
        ? 'photo_review.show_points'
        : this.focus.boxes.length > 1
          ? 'photo_review.show_boxes'
          : 'photo_review.show_focus',
  );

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
  return [asset.id, asset.checksum, asset.thumbhash, asset.isEdited, asset.updatedAt].join(':');
}
