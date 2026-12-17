import { estimateCrop } from '#lib/queries/version-match.ts';
import { geometry, identity, mapPoint, projectFocus, type Projection } from './version-geometry.ts';

const source = { width: 6000, height: 4000 };
const input = { ...source, matrix: identity };
const crop = { action: 'crop', parameters: { x: 1000, y: 800, width: 4000, height: 2400 } };
const flip = { action: 'mirror', parameters: { axis: 'horizontal' } };
const rotate = { action: 'rotate', parameters: { angle: 90 } };
const exif = {
  orientation: '1',
  capture: {
    regions: [
      {
        kind: 'af_box' as const,
        referenceWidth: 6000,
        referenceHeight: 4000,
        centerX: 3600,
        centerY: 1600,
        width: 200,
        height: 100,
      },
    ],
  },
};
const mapped: Projection = { source, output: geometry(input, [crop, flip])!, exif, manual: { x: 0.6, y: 0.4 } };

it('maps source and manual points through crops without the intermediate parent', () => {
  const { output } = mapped;
  const projected = projectFocus(mapped, output)!;
  expect(projected.manual).toEqual({ x: 1400 / 4000, y: 800 / 2400 });
  expect(projected.boxes[0]).toMatchObject({ ...projected.manual, width: 200 / 4000, height: 100 / 2400 });
  const second = geometry(output, [
    { action: 'crop', parameters: { x: 400, y: 300, width: 2200, height: 1500 } },
    rotate,
  ])!;
  expect(mapPoint({ ...mapped, output: second }, mapped.manual!)).toEqual({ x: 1000 / 1500, y: 1000 / 2200 });
  expect(projectFocus({ ...mapped, output: second }, second)!.boxes[0]).toMatchObject({
    width: 100 / 1500,
    height: 200 / 2200,
  });
  expect(mapPoint({ ...mapped, output: geometry(input, [rotate, rotate, rotate, rotate])! }, mapped.manual!)).toEqual(
    mapped.manual,
  );
});
it('applies EXIF before rotation and rejects mismatched frames or invalid operations', () => {
  const vertical = { width: 4000, height: 6000 };
  const output = geometry({ ...vertical, matrix: identity }, [rotate])!;
  expect(
    projectFocus({ source: vertical, output, exif: { ...exif, orientation: '6' } }, output)?.boxes[0],
  ).toMatchObject({ x: 0.4, y: 0.6 });
  expect(projectFocus(mapped, vertical)).toBeUndefined();
  expect(geometry(input, [{ action: 'rotate', parameters: { angle: 45 } }])).toBeUndefined();
  expect(geometry(input, [{ action: 'crop', parameters: { x: 3000, y: 0, ...source } }])).toBeUndefined();
});
it('drops a cropped-out focus instead of moving it to the border', () => {
  const output = geometry(input, [{ action: 'crop', parameters: { x: 0, y: 0, width: 1500, height: 1000 } }])!;
  expect(projectFocus({ ...mapped, output }, output)).toMatchObject({ outside: 1, boxes: [], manual: undefined });
});
it('accepts a stable crop but rejects flat or unrelated previews', () => {
  const pixels = Float32Array.from(
    { length: 96 * 96 },
    (_, i) => 128 + 65 * Math.sin((i % 96) / 5) + 40 * Math.cos(Math.floor(i / 96) / 4) + 15 * Math.sin((i % 96) / 2),
  );
  const target = Float32Array.from(
    pixels,
    (_, i) =>
      pixels[(12 + Math.floor((Math.floor(i / 96) + 0.5) * 0.75)) * 96 + 9 + Math.floor(((i % 96) + 0.5) * 0.75)],
  );
  const size = { width: 96, height: 96 };
  expect(estimateCrop(pixels, target, size, { width: 72, height: 72 })?.matrix).toEqual([1, 0, 0, 1, -9, -12]);
  expect(estimateCrop(pixels, new Float32Array(pixels.length), size, size)).toBeUndefined();
  expect(estimateCrop(pixels, pixels.slice().reverse(), size, size)).toBeUndefined();
});
