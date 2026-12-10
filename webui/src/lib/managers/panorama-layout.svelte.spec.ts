import { authManager } from '#lib/managers/auth-manager.svelte.ts';
import { eventManager } from '#lib/managers/event-manager.svelte.ts';
import { getPanoramaDisplayRatio, registerPanoramaLayoutIds } from '#lib/managers/panorama-layout.svelte.ts';
import { justifiedLayout } from '#lib/utils/layout-utils.ts';
import { toTimelineAsset } from '#lib/utils/timeline-util.ts';
import { factory } from '#test/unit/factories.ts';
import { test } from '#test/unit/fixtures.ts';
import { setPage } from '#test/unit/mocks/app-state.svelte.ts';
import { AssetTypeEnum } from '@immich/sdk';
import { expect } from 'vitest';

/** 明确投影的精简时间线资产显示正方形，原始宽高比仍保持2用于纹理与查看器。 */
test('uses a square display ratio for confirmed timeline panoramas without mutating their source ratio', () => {
  const asset = factory.timelineAsset({
    isImage: true,
    isVideo: false,
    ratio: 2,
    duration: null,
    projectionType: 'EQUIRECTANGULAR',
  });
  const before = structuredClone(asset);
  expect(getPanoramaDisplayRatio(asset, asset.ratio)).toBe(1);
  expect(asset).toEqual(before);
  expect(asset.ratio).toBe(2);
});

for (const width of [11_904, 5888]) {
  /** 完整DTO依赖已验证相机规格，不需要先写账号目录，也不修改原尺寸或EXIF。 */
  test(`uses a square display ratio for verified ${width}px X5 JPEG DTOs`, () => {
    const asset = factory.asset({
      originalFileName: 'stitched.JPG',
      width,
      height: width / 2,
      exifInfo: { make: 'Arashi Vision', model: 'Insta360 X5', exifImageWidth: width, exifImageHeight: width / 2 },
    });
    const before = structuredClone(asset);
    expect(getPanoramaDisplayRatio(asset, 2)).toBe(1);
    expect(asset).toEqual(before);
    expect(asset.width! / asset.height!).toBe(2);
  });
}

/** 显式投影同时支持DTO和时间线；其他投影不能被相同X5规格或账号目录覆盖。 */
test('honors explicit projection metadata for DTOs and timeline assets', ({ data }) => {
  authManager.setUser(data.user);
  authManager.setPreferences(factory.preferences());
  const asset = factory.asset({ width: 1200, height: 600, exifInfo: { projectionType: 'EQUIRECTANGULAR' } });
  expect(getPanoramaDisplayRatio(asset, 2)).toBe(1);
  const other = factory.asset({
    originalFileName: 'stitched.jpg',
    width: 11_904,
    height: 5952,
    exifInfo: {
      projectionType: 'FISHEYE',
      make: 'Arashi Vision',
      model: 'Insta360 X5',
      exifImageWidth: 11_904,
      exifImageHeight: 5952,
    },
  });
  registerPanoramaLayoutIds(data.user.id, [other.id]);
  expect(getPanoramaDisplayRatio(other, 2)).toBe(2);
  expect(getPanoramaDisplayRatio(toTimelineAsset(other), 2)).toBe(2);
});

/** 普通宽图、其他比例、视频及动图不因图片宽高比相似而变成正方形。 */
test('preserves non-panorama, cropped, video and animated source ratios', () => {
  const ordinary = factory.asset({ width: 1200, height: 600 });
  expect(getPanoramaDisplayRatio(ordinary, 2)).toBe(2);
  expect(getPanoramaDisplayRatio(toTimelineAsset(ordinary), 2)).toBe(2);
  const panorama = factory.asset({ width: 1200, height: 600, exifInfo: { projectionType: 'EQUIRECTANGULAR' } });
  expect(getPanoramaDisplayRatio(panorama, 1.5)).toBe(1.5);
  expect(getPanoramaDisplayRatio({ ...panorama, type: AssetTypeEnum.Video }, 2)).toBe(2);
  expect(getPanoramaDisplayRatio({ ...panorama, duration: 1 }, 2)).toBe(2);
});

/** 目录迟到结果仅影响原账号；退出登录及分享链接不能采用私人账号的识别集合。 */
test('isolates registered layout IDs across account switches and shared links', () => {
  const first = factory.user();
  const second = factory.user();
  const asset = factory.timelineAsset({
    isImage: true,
    isVideo: false,
    ratio: 2,
    duration: null,
    projectionType: null,
  });
  authManager.setUser(first);
  authManager.setPreferences(factory.preferences());
  expect(getPanoramaDisplayRatio(asset, 2)).toBe(2);
  registerPanoramaLayoutIds(first.id, [asset.id]);
  expect(getPanoramaDisplayRatio(asset, 2)).toBe(1);
  authManager.setUser(second);
  expect(getPanoramaDisplayRatio(asset, 2)).toBe(2);
  registerPanoramaLayoutIds(first.id, [asset.id, crypto.randomUUID()]);
  expect(getPanoramaDisplayRatio(asset, 2)).toBe(2);
  registerPanoramaLayoutIds(second.id, [asset.id]);
  expect(getPanoramaDisplayRatio(asset, 2)).toBe(1);
  const x5 = factory.asset({
    originalFileName: 'stitched.jpg',
    width: 5888,
    height: 2944,
    exifInfo: { make: 'Arashi Vision', model: 'Insta360 X5', exifImageWidth: 5888, exifImageHeight: 2944 },
  });
  expect(getPanoramaDisplayRatio(x5, 2)).toBe(1);
  setPage({ route: { id: '/(user)/share/[key]/[[photos=photos]]/[[assetId=id]]' } });
  expect(getPanoramaDisplayRatio(asset, 2)).toBe(2);
  expect(getPanoramaDisplayRatio(x5, 2)).toBe(2);
  authManager.reset();
  expect(getPanoramaDisplayRatio(asset, 2)).toBe(2);
  expect(asset.ratio).toBe(2);
});

/** 同一集合重新查询或仅变更返回顺序，不重复通知时间线重排。 */
test('emits layout updates only when an account catalog changes', () => {
  const user = factory.user();
  const ids = [crypto.randomUUID(), crypto.randomUUID()];
  const notifications: string[] = [];
  const stop = eventManager.on({
    PanoramaThumbnailLayout: (userId) => {
      notifications.push(userId);
    },
  });
  try {
    registerPanoramaLayoutIds(user.id, ids);
    registerPanoramaLayoutIds(user.id, [...ids].reverse());
    expect(notifications).toEqual([user.id]);
    registerPanoramaLayoutIds(user.id, [ids[0]]);
    expect(notifications).toEqual([user.id, user.id]);
  } finally {
    stop();
  }
});

/** 直接执行真实JS布局：全景按1:1参与排版，普通照片仍按2:1，两类输入都不改原资产。 */
test('uses square panorama geometry in the JavaScript fallback for DTO and timeline inputs', () => {
  const pano = factory.asset({ width: 1200, height: 600, exifInfo: { projectionType: 'EQUIRECTANGULAR' } });
  const ordinary = factory.asset({ width: 1200, height: 600 });
  const options = { rowHeight: 200, rowWidth: 900, spacing: 5, heightTolerance: 0.2 };
  for (const assets of [
    [pano, ordinary],
    [toTimelineAsset(pano), toTimelineAsset(ordinary)],
  ]) {
    const before = structuredClone(assets);
    const layout = justifiedLayout(assets, options);
    expect(layout.getWidth(0) / layout.getHeight(0)).toBeCloseTo(1, 4);
    expect(layout.getWidth(1) / layout.getHeight(1)).toBeCloseTo(2, 4);
    expect(assets).toEqual(before);
  }
});
