import { AssetTypeEnum, AssetVisibility, type AssetResponseDto } from '@immich/sdk';

// 调用方另行检查当前账号、分享状态和暂时悬停的版本。解码器再验证文件内容。
export function canDevelop(asset: AssetResponseDto) {
  return (
    asset.type === AssetTypeEnum.Image &&
    asset.hasMetadata &&
    !!asset.checksum &&
    !asset.isOffline &&
    !asset.isTrashed &&
    (asset.visibility === AssetVisibility.Timeline || asset.visibility === AssetVisibility.Archive) &&
    /\.nef$/i.test(asset.originalFileName)
  );
}
