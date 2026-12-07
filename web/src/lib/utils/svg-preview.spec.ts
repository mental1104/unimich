import { getAssetUrls, targetImageSize } from '#lib/utils.ts';
import { isSvgImage, isWebCompatibleImage } from '#lib/utils/asset-utils.ts';
import { factory } from '#test/unit/factories.ts';
import { AssetMediaSize } from '@immich/sdk';

/** 原图选择必须兼容历史 MIME，同时保持编辑版本和分享权限边界。 */
describe('SVG preview URLs', () => {
  /** 标准 MIME 和历史别名都直接显示 SVG 原图，列表仍请求原有缩略图。 */
  it.each(['image/svg+xml', 'image/svg'])('uses vector originals for %s', (originalMimeType) => {
    const asset = factory.asset({ originalMimeType });
    expect(isSvgImage(asset)).toBe(true);
    expect(isWebCompatibleImage(asset)).toBe(true);
    const urls = getAssetUrls(asset);
    expect(urls.preview).toContain(`/assets/${asset.id}/original`);
    expect(urls.original).toBe(urls.preview);
    expect(urls.thumbnail).toContain('size=thumbnail');
  });

  /** 不允许下载或隐藏元数据的分享始终使用转换预览，不借 SVG 绕过限制。 */
  it.each([
    { allowDownload: false, showMetadata: true },
    { allowDownload: true, showMetadata: false },
  ])('retains share restrictions: %j', (permissions) => {
    const asset = factory.asset({ originalMimeType: 'image/svg+xml' });
    const urls = getAssetUrls(asset, factory.sharedLink(permissions));
    expect(urls.preview).toContain('size=preview');
    expect(urls.original).toBe(urls.preview);
  });

  /** 位图和已编辑成片保持原预览规则，RAW 放大继续使用转换后的 fullsize。 */
  it('preserves raster, edited, and unsupported-image selection', () => {
    const photo = factory.asset({ originalMimeType: 'image/jpeg' });
    const edited = factory.asset({ originalMimeType: 'image/svg+xml', isEdited: true });
    expect(getAssetUrls(photo).preview).toContain('size=preview');
    expect(isSvgImage(edited)).toBe(false);
    expect(getAssetUrls(edited).preview).toContain('size=preview');
    expect(isSvgImage({ originalMimeType: undefined, isEdited: false })).toBe(false);
    expect(targetImageSize(factory.asset({ originalMimeType: 'image/x-sony-arw' }), true)).toBe(
      AssetMediaSize.Fullsize,
    );
  });
});
