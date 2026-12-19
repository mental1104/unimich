import { highlightCurve, refine } from './detail.ts';
import { recipes, type Recipe } from './recipe.ts';
import { EDGE, lookTable } from './render-look.ts';

describe('NEF highlight and texture development', () => {
  it('reserves highlight levels while preserving endpoints and monotonicity', () => {
    expect(highlightCurve[0]).toBe(0);
    expect(highlightCurve[255]).toBe(255);
    expect(highlightCurve[100]).toBeGreaterThan(100);
    expect(highlightCurve[240]).toBeLessThan(250);
    expect(highlightCurve.every((value, i) => i === 0 || value >= highlightCurve[i - 1])).toBe(true);
  });
  it('smooths flat fields and limits edge enhancement without changing alpha or shifting the frame', () => {
    const image = new ImageData(5, 7);
    image.data.fill(110);
    const at = (x: number, y: number) => 4 * (5 * y + x);
    image.data.set([112, 112, 112, 255], at(2, 1));
    image.data.set([135, 155, 175, 255], at(2, 4));
    refine(image);
    expect([...image.data.slice(at(2, 1), at(2, 1) + 4)]).toEqual([110, 110, 110, 255]);
    expect([...image.data.slice(at(2, 4), at(2, 4) + 4)]).toEqual([142, 162, 182, 255]);
    expect(image.data[at(2, 6)]).toBe(110);
    expect(image.data[at(0, 4)]).toBe(110);
  });
  it('retains separate tones at both ends under strong contrast and keeps the previous mapping available', () => {
    const recipe: Recipe = {
      ...recipes[0],
      format: 'NP3',
      contrast: 0.5,
      shadows: 0.22,
      highlights: -0.26,
      whites: 0.2,
      blacks: -0.17,
      gradingVersion: 3,
    };
    const index = (n: number) => 4 * n * (1 + EDGE + EDGE ** 2);
    const current = lookTable(recipe),
      legacy = lookTable({ ...recipe, gradingVersion: 2 });
    expect(current[index(2)]).toBeGreaterThan(current[index(0)]);
    expect(current[index(EDGE - 3)]).toBeLessThan(current[index(EDGE - 1)]);
    expect(legacy[index(2)]).toBe(0);
    expect(legacy[index(EDGE - 3)]).toBe(255);
  });
});
