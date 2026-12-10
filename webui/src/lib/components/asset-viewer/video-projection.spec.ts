import { describe, expect, it } from 'vitest';
import { usePanoramaVideo } from './video-projection.ts';

/** 自动识别受限于完整投影标记或 Insta360 2:1 MP4，覆盖值仅作用于当前资源。 */
describe('video projection selection', () => {
  const exported = {
    id: 'a',
    originalFileName: 'export.MP4',
    exifInfo: { make: 'Arashi Vision', model: 'Insta360 X5', exifImageWidth: 7680, exifImageHeight: 3840 },
  };

  /** 缺失投影标记的 Insta360 全景导出默认进入可拖拽视口。 */
  it('defaults Insta360 2:1 MP4 exports to panorama', () => {
    expect(usePanoramaVideo('a', null, undefined, exported)).toBe(true);
    expect(usePanoramaVideo('a', null, { id: 'a', enabled: false }, exported)).toBe(false);
  });

  /** INSV 可复用视频视口，但原始双鱼眼不能只凭扩展名和比例自动展开。 */
  it('requires explicit projection for automatic INSV panorama playback', () => {
    const insv = { ...exported, originalFileName: 'source.INSV' };
    expect(usePanoramaVideo('a', 'EQUIRECTANGULAR', undefined, insv)).toBe(true);
    expect(usePanoramaVideo('a', null, undefined, insv)).toBe(false);
    expect(usePanoramaVideo('a', 'FISHEYE', undefined, insv)).toBe(false);
    expect(usePanoramaVideo('a', null, { id: 'a', enabled: true }, insv)).toBe(true);
    expect(usePanoramaVideo('a', 'EQUIRECTANGULAR', { id: 'a', enabled: false }, insv)).toBe(false);
  });

  /** 只凭尺寸、机型或原始文件扩展名都不能判为已拼接全景。 */
  it('keeps ordinary, reframed and raw footage flat', () => {
    expect(
      usePanoramaVideo('a', null, undefined, { ...exported, exifInfo: { ...exported.exifInfo, make: 'Other' } }),
    ).toBe(false);
    expect(
      usePanoramaVideo('a', null, undefined, {
        ...exported,
        exifInfo: { ...exported.exifInfo, exifImageHeight: 4320 },
      }),
    ).toBe(false);
    expect(usePanoramaVideo('a', null, undefined, { ...exported, originalFileName: 'raw.insv' })).toBe(false);
    expect(usePanoramaVideo('b', null, undefined, exported)).toBe(false);
  });

  /** 显式投影优先，不能把双鱼眼或其他投影当作等距柱状输入。 */
  it('prefers explicit projection over export dimensions', () => {
    expect(usePanoramaVideo('a', 'FISHEYE', undefined, exported)).toBe(false);
    expect(
      usePanoramaVideo('a', null, undefined, {
        ...exported,
        exifInfo: { ...exported.exifInfo, projectionType: 'FISHEYE' },
      }),
    ).toBe(false);
    expect(
      usePanoramaVideo('a', null, undefined, { ...exported, exifInfo: { projectionType: 'EQUIRECTANGULAR' } }),
    ).toBe(true);
  });
  /** 缺失标记的视频保持普通播放，已标记全景沿用上游入口。 */
  it('uses explicit metadata by default', () => {
    expect(usePanoramaVideo('a', undefined, undefined)).toBe(false);
    expect(usePanoramaVideo('a', 'FISHEYE', undefined)).toBe(false);
    expect(usePanoramaVideo('a', 'EQUIRECTANGULAR', undefined)).toBe(true);
  });

  /** 无元数据 MP4 可进入全景模式，也可从全景退回平面播放。 */
  it('allows both manual directions', () => {
    expect(usePanoramaVideo('a', null, { id: 'a', enabled: true })).toBe(true);
    expect(usePanoramaVideo('a', 'EQUIRECTANGULAR', { id: 'a', enabled: false })).toBe(false);
  });

  /** 导航或 Live Photo 播放 ID 改变后，旧选择不能污染新视频。 */
  it('ignores an override for a different playback asset', () => {
    expect(usePanoramaVideo('b', null, { id: 'a', enabled: true })).toBe(false);
    expect(usePanoramaVideo('b', 'EQUIRECTANGULAR', { id: 'a', enabled: false })).toBe(true);
  });
});
