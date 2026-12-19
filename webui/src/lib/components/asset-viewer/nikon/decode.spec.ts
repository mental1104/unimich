import { describe, expect, it } from 'vitest';
import { nefFormat } from './decode-container.ts';
import { decodeNef } from './decode.ts';

// 仅构造合成 TIFF 及明暗两块 Bayer 数据，原始左亮右暗，按方向 6 旋转后上亮下暗。
function container({
  littleEndian = true,
  make = 'NIKON CORPORATION',
  dng = false,
  width = 1024,
  cfa = true,
  offset = 140,
} = {}) {
  const rawSize = 1024 * 700 * 2;
  const bytes = new ArrayBuffer(512 + rawSize);
  const view = new DataView(bytes);
  let pos = 0;
  const short = (value: number) => {
    view.setUint16(pos, value, littleEndian);
    pos += 2;
  };
  const long = (value: number) => {
    view.setUint32(pos, value, littleEndian);
    pos += 4;
  };
  const entry = (tag: number, type: number, value: number, count = 1) => {
    short(tag);
    short(type);
    long(count);
    if (type === 3 && count === 1) {
      short(value);
      short(0);
    } else {
      long(value);
    }
  };
  short(littleEndian ? 0x49_49 : 0x4d_4d);
  short(42);
  long(8);
  short(dng ? 6 : 5);
  entry(254, 4, 1);
  entry(271, 2, 88, 18);
  entry(272, 2, 112, 12);
  entry(274, 3, 6);
  entry(330, 4, offset);
  if (dng) {
    entry(50_706, 1, 1, 4);
  }
  new Uint8Array(bytes, 88, 18).set(new TextEncoder().encode(make));
  new Uint8Array(bytes, 112, 12).set(new TextEncoder().encode('NIKON D7000'));
  pos = 140;
  short(13);
  entry(254, 4, 0);
  entry(256, 4, width);
  entry(257, 4, 700);
  entry(258, 3, 16);
  entry(259, 3, 1);
  entry(262, 3, cfa ? 32_803 : 2);
  entry(273, 4, 512);
  entry(277, 3, 1);
  entry(278, 4, 700);
  entry(279, 4, rawSize);
  entry(284, 3, 1);
  entry(33_421, 3, 0x00_02_00_02, 2);
  entry(33_422, 1, 0x02_01_01_00, 4);
  return { bytes, view };
}

describe('NEF decoder', () => {
  it('develops synthetic Bayer data using LibRaw and honors the camera orientation', async () => {
    const { bytes, view } = container();
    for (let i = 0; i < 1024 * 700; i++) {
      view.setUint16(512 + i * 2, i % 1024 < 512 ? 5000 : 1000, true);
    }
    const image = await decodeNef(bytes, new AbortController().signal);
    expect(image.width).toBe(700);
    expect(image.height).toBeGreaterThan(image.width);
    expect(image.data[0]).toBeGreaterThan(image.data.at(-image.width * 4)!);
    expect(image.data[3]).toBe(255);
  });

  it.each([true, false])('recognizes only the marker inside the raw strip, littleEndian=%s', (littleEndian) => {
    const { bytes, view } = container({ littleEndian });
    view.setUint32(450, 0xff_10_ff_50);
    expect(nefFormat(bytes)).toBe('classic');
    view.setUint32(512, 0xff_10_ff_50);
    expect(nefFormat(bytes)).toBe('he');
  });

  it('rejects other brands, DNG and previews without raw pixels', () => {
    expect(() => nefFormat(container({ make: 'OTHER' }).bytes)).toThrow('Expected a Nikon NEF');
    expect(() => nefFormat(container({ dng: true }).bytes)).toThrow('Expected a Nikon NEF');
    expect(() => nefFormat(container({ cfa: false }).bytes)).toThrow('Missing NEF raw strip');
  });

  it('rejects out-of-bounds strips and excessive allocations before decoding', () => {
    expect(() => nefFormat(container().bytes.slice(0, -1))).toThrow('Invalid NEF raw strip');
    expect(() => nefFormat(container({ width: 50_000 }).bytes)).toThrow('Invalid NEF dimensions');
    expect(() => nefFormat(container({ offset: 5_000_000 }).bytes)).toThrow(RangeError);
  });

  it('aborts without transferring a buffer when already canceled', async () => {
    const { bytes } = container();
    await expect(decodeNef(bytes, AbortSignal.abort())).rejects.toMatchObject({ name: 'AbortError' });
    expect(bytes.byteLength).toBe(512 + 1024 * 700 * 2);
  });

  it('supports canceling an active worker and transfers ownership of the input', async () => {
    const controller = new AbortController();
    const { bytes } = container();
    const result = decodeNef(bytes, controller.signal);
    controller.abort();
    await expect(result).rejects.toMatchObject({ name: 'AbortError' });
    expect(bytes.byteLength).toBe(0);
  });

  it('reports invalid original data from the worker', async () => {
    await expect(decodeNef(new ArrayBuffer(512), new AbortController().signal)).rejects.toThrow('Invalid TIFF header');
  });
});
