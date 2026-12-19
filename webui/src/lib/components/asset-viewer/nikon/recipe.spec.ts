import { describe, expect, it } from 'vitest';
import { isRecipe, parseRecipe, recipes } from './recipe.ts';

// 仅用合成字段覆盖大端 TLV、版本、曲线和带注释的变长容器。
type Entry = [number, Uint8Array];
const text = (s: string) => new TextEncoder().encode(s);

function pictureControl(entries: Entry[]) {
  let length = 8;
  for (const [, data] of entries) {
    length += 8 + data.length;
  }
  const bytes = new Uint8Array(length);
  bytes.set(text('NCP'));
  const data = new DataView(bytes.buffer);
  let pos = 4;
  for (const [key, value] of entries) {
    data.setUint32(pos, key);
    data.setUint32(pos + 4, value.length);
    bytes.set(value, pos + 8);
    pos += 8 + value.length;
  }
  return bytes.buffer;
}

function profile(version = '0310', base = 32): Entry[] {
  return [
    [256, text(version)],
    [512, text('Demo'.padEnd(20, '\0'))],
    [768, Uint8Array.of(0, base)],
  ];
}

function flexible(curve = false): Entry[] {
  const mix = new Uint8Array(28).fill(128);
  mix.set([148, 88, 158], 3);
  const zones = Uint8Array.of(128, 42, 156, 131, 128, 0, 128, 128, 129, 25, 144, 115, 1, 1, 1, 0, 204, 1, 103, 1);
  const tones = curve ? [1, 1, 1, 1, 1] : [142, 118, 200, 108, 126];
  return [
    ...profile(),
    ...[...tones, 153].map((n, i): Entry => [(25 + i) * 256, Uint8Array.of(n, 1)]),
    [31 * 256, mix],
    [32 * 256, zones],
  ];
}

describe('Nikon Picture Control', () => {
  it('keeps built-ins unique and safely restorable', () => {
    expect(recipes[0]).toMatchObject({ id: 'original', saturation: 0, contrast: 0 });
    expect(new Set(recipes.map((r) => r.id)).size).toBe(recipes.length);
    for (const r of recipes) {
      const json = JSON.stringify(r);
      expect(isRecipe(JSON.parse(json))).toBe(true);
    }
    expect(isRecipe({ ...recipes[0], grading: [null, null, null] })).toBe(false);
    expect(isRecipe({ ...recipes[0], curve: [0, 1] })).toBe(false);
    expect(isRecipe({ ...recipes[0], brightness: NaN })).toBe(false);
  });

  it('decodes flexible color, hue over 255 degrees and zone order', () => {
    const input = pictureControl(flexible());
    const parsed = parseRecipe(input);
    expect(parsed).toMatchObject({
      name: 'Demo',
      format: 'NP3',
      contrast: 0.14,
      highlights: -0.1,
      shadows: 0.72,
      whites: -0.2,
      blacks: -0.02,
      saturation: 0.25,
      balance: -0.25,
      blending: 0.76,
      grading: [
        { hue: 281, saturation: 0.16, brightness: -0.13 },
        { hue: 0, saturation: 0, brightness: 0 },
        { hue: 42, saturation: 0.28, brightness: 0.03 },
      ],
    });
    expect(parsed.channels).toHaveLength(8);
    expect(parsed.channels?.[1]).toEqual({ hue: 6, saturation: -0.4, brightness: 0.3 });
    expect(parseRecipe(input).id).toBe(parsed.id);
  });

  it('resamples the full LUT after an arbitrary comment and ignores inactive tone fields', () => {
    const curve = new Uint8Array(578);
    curve.set(text('I0'));
    const lut = new DataView(curve.buffer);
    for (let i = 0; i <= 256; i++) {
      lut.setUint16(64 + i * 2, Math.round(32_767 * (1 - i / 256)));
    }
    const entries: Entry[] = [...flexible(true), [0x1_01_00, text('comment')], [2, curve]];
    const r = parseRecipe(pictureControl(entries));
    expect(r.contrast).toBe(0);
    expect(r.saturation).toBe(0.25);
    expect(r.curve).toHaveLength(256);
    expect(r.curve?.[0]).toBe(1);
    expect(r.curve?.[64]).toBeCloseTo(1 - 64 / 255, 4);
    expect(r.curve?.[255]).toBe(0);
    lut.setUint16(64, 32_768);
    expect(() => parseRecipe(pictureControl(entries))).toThrow();
  });

  it('decodes monochrome NCP and classic NP3 quarter-step controls', () => {
    const ncp = new Uint8Array(36);
    ncp.set(text('0100Neutral'));
    ncp.set([6, 77, 0, 255, 130, 130, 128, 255, 255], 24);
    expect(parseRecipe(pictureControl([[1, ncp]]))).toMatchObject({
      name: 'Neutral',
      format: 'NCP',
      saturation: -1,
      contrast: 0.4,
    });
    const classic: Entry[] = [
      ...profile('0300', 1),
      ...[136, 128, 124, 132].map((n, i): Entry => [(8 + i) * 256, Uint8Array.of(n, 4)]),
    ];
    expect(parseRecipe(pictureControl(classic))).toMatchObject({
      format: 'NP3',
      contrast: 0.4,
      saturation: -0.2,
      hue: 5,
    });
  });

  it('rejects unsupported, incomplete, oversized or ambiguous data', () => {
    for (const entries of [profile('0200'), flexible(true), flexible().slice(0, -1), [...flexible(), ...profile()]]) {
      expect(() => parseRecipe(pictureControl(entries))).toThrow();
    }
    const input = pictureControl(flexible());
    expect(() => parseRecipe(input.slice(0, -4))).toThrow();
    expect(() => parseRecipe(new ArrayBuffer(4097))).toThrow();
    const data = new DataView(input);
    data.setUint32(8, 0xff_ff_ff_ff);
    expect(() => parseRecipe(input)).toThrow();
    data.setUint32(0, 0);
    expect(() => parseRecipe(input)).toThrow();
  });
});
