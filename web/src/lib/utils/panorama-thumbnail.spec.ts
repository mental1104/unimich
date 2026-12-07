import { projectPanoramaSphere } from '#lib/utils/panorama-thumbnail.ts';
import { describe, expect, it } from 'vitest';

/** 使用人工经纬颜色纹理验证实际球面映射，不依赖照片文件或截图快照。 */
describe(projectPanoramaSphere.name, () => {
  /** 纬度由蓝色编码、经度由红色编码，透明角落区分真实投影和仅裁圆图片。 */
  it('maps longitude and latitude onto a transparent spherical disk', () => {
    const source = new ImageData(128, 64);
    for (let y = 0; y < 64; y++)
      for (let x = 0; x < 128; x++) {
        const index = (y * 128 + x) * 4;
        source.data.set([x * 2, 100, y * 4, 255], index);
      }
    const output = projectPanoramaSphere(source, 9);
    /** @param x 输出横坐标。@param y 输出纵坐标。@returns 对应RGBA像素值。 */
    const pixel = (x: number, y: number) => [...output.data.slice((y * 9 + x) * 4, (y * 9 + x) * 4 + 4)];
    expect(pixel(0, 0)).toEqual([0, 0, 0, 0]);
    expect(pixel(4, 4)).toEqual([127, 100, 126, 255]);
    expect(pixel(6, 4)[0]).toBeGreaterThan(pixel(2, 4)[0]);
    expect(pixel(4, 6)[2]).toBeGreaterThan(pixel(4, 2)[2]);
    expect(source.data[0]).toBe(0);
    expect(source.data[3]).toBe(255);
  });

  /** 裁切全景和非法尺寸不进入完整球面映射，调用方可安全保留普通缩略图。 */
  it('rejects cropped textures and unbounded output sizes', () => {
    expect(() => projectPanoramaSphere(new ImageData(100, 100))).toThrow('Unsupported');
    expect(() => projectPanoramaSphere(new ImageData(128, 64), 1024)).toThrow('Unsupported');
    expect(() => projectPanoramaSphere(new ImageData(128, 64), 2.5)).toThrow('Unsupported');
  });
});
