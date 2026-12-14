import type { FramingEntry } from '#lib/queries/framing.query.ts';
import type { CompositionAnalysis } from './composition-geometry.ts';
import { portraitMeasure, rankPortraits } from './portrait-ranking.ts';

type Detection = CompositionAnalysis['points'][number];
const person: Detection = {
  kind: 'person',
  x: 0.4,
  y: 0.5,
  confidence: 0.9,
  box: { x: 0.2, y: 0.1, width: 0.4, height: 0.8 },
};
const face: Detection = { ...person, kind: 'face', y: 0.7, box: { x: 0.3, y: 0.6, width: 0.2, height: 0.2 } };
const eyes: Detection[] = [
  { kind: 'eye', x: 0.35, y: 0.67, confidence: 0.9 },
  { kind: 'eye', x: 0.45, y: 0.69, confidence: 0.9 },
];
function photo(...points: Detection[]): FramingEntry {
  return { id: 'photo', version: 'v', snow: 0, portrait: 0, analysis: { width: 400, height: 300, points } };
}

describe('Portrait ranking', () => {
  it('compares intersections by diagonal and vertical guides by width', () => {
    const entry = photo({ ...person, x: 1 / 3, y: 0.8 });
    expect(portraitMeasure(entry, 'thirdsLine', 'auto')).toMatchObject({
      distance: 0,
      axes: 'x',
      target: { x: 1 / 3, y: 0.8 },
    });
    expect(portraitMeasure(entry, 'thirds', 'auto')?.distance).toBeCloseTo(((0.8 - 2 / 3) * 300) / 500);
    const centered = photo({ ...person, x: 0.5, y: 0.1 });
    expect(portraitMeasure(centered, 'axis', 'body')?.distance).toBe(0);
    expect(portraitMeasure(centered, 'center', 'body')?.distance).toBeCloseTo(0.24);
  });

  it('measures golden sections on the nearest side of each axis', () => {
    const entry = photo({ ...person, x: 0.7, y: 0.2 });
    const target = portraitMeasure(entry, 'golden', 'auto')!.target;
    expect(target.x).toBeCloseTo(0.618034, 6);
    expect(target.y).toBeCloseTo(0.381966, 6);
    expect(portraitMeasure(entry, 'goldenLine', 'auto')?.distance).toBeCloseTo(0.7 - target.x);
  });

  it('uses the saved point first and respects explicit anchors regardless of the topic score', () => {
    const entry = photo(person, face, ...eyes, { ...person, kind: 'silhouette', x: 0.36 });
    entry.manual = { x: 0, y: 0.3 };
    expect(portraitMeasure(entry, 'center', 'auto')?.point.kind).toBe('manual');
    expect(portraitMeasure(entry, 'center', 'face')?.point.kind).toBe('face');
    expect(portraitMeasure(entry, 'center', 'body')?.point.kind).toBe('silhouette');
    expect(portraitMeasure(entry, 'center', 'eyes')?.point.kind).toBe('eyes');
    expect(portraitMeasure(photo(face, ...eyes), 'center', 'auto')?.point.kind).toBe('eyes');
    expect(portraitMeasure(photo(face), 'center', 'auto')?.point.kind).toBe('face');
    expect(portraitMeasure(photo(face), 'center', 'body')).toBeUndefined();
  });

  it('requires a unique pair of eyes and always compares its height to the upper third', () => {
    const entry = photo(person, face, ...eyes);
    entry.manual = { x: 0.8, y: 1 / 3 };
    const result = portraitMeasure(entry, 'eyeLine', 'manual')!;
    expect(result.point.kind).toBe('eyes');
    expect(result.axes).toBe('y');
    expect(result.target.x).toBe(result.point.x);
    expect(result.distance).toBeCloseTo(0.68 - 1 / 3);
    expect(portraitMeasure(photo(face, eyes[0]), 'eyeLine', 'auto')).toBeUndefined();
    expect(portraitMeasure(photo(...eyes), 'eyeLine', 'auto')).toBeUndefined();
  });

  it('uses group bounds and never guesses which individual was intended', () => {
    const entry = photo(person, face, ...eyes, {
      ...person,
      x: 0.8,
      box: { x: 0.7, y: 0.15, width: 0.2, height: 0.7 },
    });
    expect(portraitMeasure(entry, 'center', 'auto')?.point.kind).toBe('group');
    expect(portraitMeasure(entry, 'center', 'group')?.point.x).toBeCloseTo(0.55);
    expect(portraitMeasure(entry, 'center', 'body')).toBeUndefined();
    expect(portraitMeasure(entry, 'eyeLine', 'auto')).toBeUndefined();
    expect(portraitMeasure(photo(person, { ...person, box: undefined }), 'center', 'auto')).toBeUndefined();
  });

  it('keeps ties stable and unmeasured items last in both directions without changing the input', () => {
    const entries = [
      photo({ ...person, kind: 'saliency' }),
      photo(person),
      photo({ ...person, x: 0.5 }),
      photo({ ...person, x: NaN }),
      photo(person),
      photo({ ...person, kind: 'peak' }),
    ].map((entry, i) => ({ ...entry, id: String(i) }));
    const order = (farthest: boolean) =>
      rankPortraits(entries, 'center', 'auto', farthest).map(({ entry }) => entry.id);
    expect(order(false)).toEqual(['2', '1', '4', '0', '3', '5']);
    expect(order(true)).toEqual(['1', '4', '2', '0', '3', '5']);
    expect(entries.map(({ id }) => id)).toEqual(['0', '1', '2', '3', '4', '5']);
  });
});
