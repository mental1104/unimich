import type { AssetResponseDto } from '@immich/sdk';

/** 当前资源的临时投影选择；不跨资源保存，也不写入服务端。 */
export interface VideoProjectionOverride {
  id: string;
  enabled: boolean;
}

/**
解析视频的显示模式；手动选择只对相同播放 ID 生效。
@param id 实际播放资源 ID，可为 Live Photo 视频 ID。
@param projection 实际播放视频的投影名称，显式其他投影优先于导出规格推断。
@param override 用户临时选择；undefined 表示使用元数据。
@param asset 当前视频的文件与 EXIF 信息；ID 不符时不能用于推断 Live Photo 视频。
@returns 是否使用可拖拽的平面透视全景视口。
*/
export const usePanoramaVideo = (
  id: string,
  projection: string | null | undefined,
  override: VideoProjectionOverride | undefined,
  asset?: Pick<AssetResponseDto, 'id' | 'originalFileName' | 'exifInfo'>,
): boolean => {
  if (override?.id === id) {
    return override.enabled;
  }

  const exif = asset?.id === id ? asset.exifInfo : undefined;
  const explicitProjection = projection || exif?.projectionType;
  if (explicitProjection) {
    return explicitProjection.toUpperCase() === 'EQUIRECTANGULAR';
  }

  // Studio 的完整全景导出使用 2:1；额外要求 Insta360 来源和 MP4，避免普通宽屏视频误入。
  const width = exif?.exifImageWidth;
  const height = exif?.exifImageHeight;
  return Boolean(
    asset &&
    /\.mp4$/i.test(asset.originalFileName) &&
    (exif?.make === 'Arashi Vision' || exif?.make === 'Insta360') &&
    /^Insta360\b/i.test(exif?.model ?? '') &&
    width &&
    height &&
    Number.isFinite(width) &&
    Number.isFinite(height) &&
    width > 0 &&
    height > 0 &&
    width === height * 2,
  );
};
