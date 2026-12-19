import { recipes } from './recipe.ts';
import { gainTable } from './render-look.ts';
import { defaults, restore } from './studio.ts';
import { toneCurve, validTone } from './tone.ts';

function gray(scale: number) {
  const image = new ImageData(256, 2);
  for (let i = 0; i < image.data.length; i++) image.data[i] = (Math.floor(i / 4) % 256) * scale;
  return image;
}

describe('camera tone', () => {
  it('adjusts midtones monotonically, preserves endpoints and uses one neutral mapping for RGB', () => {
    const curve = toneCurve(gray(0.65), gray(1))!;
    expect(validTone(curve)).toBe(true);
    expect(curve[96]).toBeGreaterThan(120);
    const lut = gainTable(0, 0, curve);
    expect([...lut.slice(384, 387)]).toEqual([curve[96], curve[96], curve[96]]);
    expect(gainTable(0, 0)[384]).toBe(96);
    expect(toneCurve(gray(0), gray(1))).toBeUndefined();
  });
  it('rejects damaged curves and keeps legacy metadata unchanged', () => {
    const tone = toneCurve(gray(1), gray(0.8));
    const stored = { recipe: recipes[0], adjustments: { ...defaults, tone }, version: 1, digest: 'same' };
    expect(restore(stored, 'same')?.adjustments.tone).toEqual(tone);
    expect(restore({ ...stored, adjustments: defaults }, 'same')?.adjustments.tone).toBeUndefined();
    expect(restore({ ...stored, adjustments: { ...defaults, tone: [1] } }, 'same')).toBeUndefined();
    expect(validTone(Array.from({ length: 256 }, (_, i) => (i === 44 ? 15 : i)))).toBe(false);
  });
});
