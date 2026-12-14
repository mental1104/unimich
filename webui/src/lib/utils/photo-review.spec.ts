import {
  bandRatio,
  bands,
  comparisonRows,
  estimateFocusPoints,
  focusZoom,
  lumaMask,
  photoSettings,
  projectRegion,
  sameSource,
  sampleLuma,
  samplePreview,
  validHistogram,
  type Histogram,
} from '#lib/utils/photo-review.ts';
import { factory } from '#test/unit/factories.ts';
import { t } from 'svelte-i18n';
import { get } from 'svelte/store';

const box = {
  kind: 'af_box' as const,
  referenceWidth: 400,
  referenceHeight: 200,
  centerX: 100,
  centerY: 20,
  width: 20,
  height: 40,
};
const landscape = { width: 800, height: 400 };
const portrait = { width: 400, height: 800 };

describe('photo review', () => {
  it.each([
    [1, 0.25, 0.1],
    [2, 0.75, 0.1],
    [3, 0.75, 0.9],
    [4, 0.25, 0.9],
    [5, 0.1, 0.25],
    [6, 0.9, 0.25],
    [7, 0.9, 0.75],
    [8, 0.1, 0.75],
  ])('projects a camera rectangle through EXIF orientation %d', (orientation, x, y) => {
    const swapped = orientation >= 5;
    expect(projectRegion(box, String(orientation), swapped ? portrait : landscape)).toEqual({
      x,
      y,
      width: swapped ? 0.2 : 0.05,
      height: swapped ? 0.05 : 0.2,
      subject: false,
      round: false,
    });
  });
  it('withholds invalid or ambiguous coordinates and keeps IDs out of measured boxes', () => {
    expect(projectRegion(box, '1', portrait)).toBeUndefined();
    expect(projectRegion(box, undefined, landscape)).toBeUndefined();
    expect(projectRegion({ ...box, kind: 'af_point', pointCode: 'A1' }, '1', landscape)).toBeUndefined();
    expect(projectRegion({ ...box, centerX: 400 }, '1', landscape)).toBeUndefined();
    expect(projectRegion({ ...box, width: undefined }, '1', landscape)).toBeUndefined();
  });
  const nikon = {
    model: 'NIKON Z5_2',
    exifImageWidth: 6048,
    exifImageHeight: 4032,
    orientation: '1',
    capture: {
      afAreaMode: 'auto',
      regions: ['G11', 'G12', 'A1', 'M23'].map((pointCode) => ({
        kind: 'af_point' as const,
        source: 'Nikon:AFInfo2/0402',
        pointCode,
      })),
    },
  };
  const fx = { width: 1440, height: 960 };
  it('distinguishes an estimated AF grid from an exact region and rotates all point IDs', () => {
    const [left, center, first, last] = estimateFocusPoints(nikon, fx);
    expect(left.x).toBeCloseTo(0.457);
    expect(center.x).toBeCloseTo(0.5);
    expect(center.y).toBe(0.5);
    expect(first.x).toBeLessThan(0.05);
    expect(first.y).toBeLessThan(0.1);
    expect(last.x).toBeGreaterThan(0.95);
    expect(last.y).toBeGreaterThan(0.9);
    const rotated = estimateFocusPoints({ ...nikon, orientation: '8' }, { width: 960, height: 1440 });
    expect(rotated).toHaveLength(4);
    expect(rotated[0]).toEqual({ code: 'G11', x: 0.5, y: 1 - left.x });
    expect(estimateFocusPoints({ ...nikon, exifImageWidth: 6064, exifImageHeight: 4040 }, fx)).toHaveLength(4);
  });
  it('does not transfer a full-frame AF grid to unknown layouts, crops or invalid sets', () => {
    const { capture } = nikon;
    const [point] = capture.regions;
    for (const change of [
      { model: 'NIKON Z50_2' },
      { exifImageWidth: 3984, exifImageHeight: 2656 },
      { orientation: '6' },
      { orientation: undefined },
      { capture: { ...capture, afAreaMode: 'single' } },
      { capture: { ...capture, regions: [point, point] } },
      ...[
        { source: 'Nikon:AFInfo2/0401' },
        { pointCode: 'N1' },
        { pointCode: 'G01' },
        { pointCode: 'M24' },
        { pointCode: 'G0' },
      ].map((value) => ({ capture: { ...capture, regions: [point, { ...point, ...value }] } })),
    ]) {
      expect(estimateFocusPoints({ ...nikon, ...change }, fx)).toEqual([]);
    }
  });
  const nikon81 = {
    make: 'NIKON CORPORATION',
    model: 'NIKON Z 6_2',
    exifImageWidth: 6048,
    exifImageHeight: 4024,
    orientation: '1',
    capture: {
      afAreaMode: 'auto',
      regions: ['A1', 'E5', 'I9'].map((pointCode) => ({
        kind: 'af_point' as const,
        source: 'Nikon:AFInfo2/0301',
        pointCode,
      })),
    },
  };
  it.each([
    ['NIKON Z 6_2', 6048, 4024, 588],
    ['NIKON Z 5', 6016, 4016, 592],
  ] as const)('uses the 81-point FX calibration for %s and rotates from the sensor frame', (model, w, h, y) => {
    const photo = { ...nikon81, model, exifImageWidth: w, exifImageHeight: h };
    const [first, center, last] = estimateFocusPoints(photo, fx);
    expect(first).toEqual({ code: 'A1', x: 880 / w, y: y / h });
    expect(center).toEqual({ code: 'E5', x: 0.5, y: 0.5 });
    expect(last).toEqual({ code: 'I9', x: (w - 880) / w, y: (h - y) / h });
    const rotated = estimateFocusPoints({ ...photo, orientation: '6' }, { width: 960, height: 1440 });
    expect(rotated[0]).toEqual({ code: 'A1', x: 1 - first.y, y: first.x });
    expect(estimateFocusPoints({ ...photo, orientation: '2' }, fx)[0]).toEqual({ ...first, x: 1 - first.x });
    const regions = [...'ABCDEFGHI'].flatMap((row) =>
      Array.from({ length: 9 }, (_, i) => ({ ...photo.capture.regions[0], pointCode: row + (i + 1) })),
    );
    expect(estimateFocusPoints({ ...photo, capture: { afAreaMode: 'auto_people', regions } }, fx)).toHaveLength(81);
  });
  it('does not mix Nikon 0301 and 0402, or extrapolate from invalid 81-point layouts', () => {
    const { capture } = nikon81;
    const [point] = capture.regions;
    for (const change of [
      { model: 'NIKON Z 7_2' },
      { model: 'NIKON Z 5' },
      { make: 'Canon' },
      { exifImageWidth: 4032, exifImageHeight: 2680 },
      { orientation: '9' },
      { capture: { ...capture, afAreaMode: 'tracking_3d' } },
      { capture: { ...capture, afAreaMode: 'wide_s' } },
      { capture: { ...capture, regions: [point, point] } },
      ...[
        { source: 'Nikon:AFInfo2/0402' },
        { pointCode: 'J5' },
        { pointCode: 'A10' },
        { pointCode: 'E05' },
        { pointCode: 'E0' },
      ].map((value) => ({ capture: { ...capture, regions: [point, { ...point, ...value }] } })),
    ]) {
      expect(estimateFocusPoints({ ...nikon81, ...change }, fx)).toEqual([]);
    }
  });
  it('retains the subject distinction for a center and a circular area', () => {
    const subject = { ...box, kind: 'subject' as const, height: undefined, width: undefined };
    expect(projectRegion(subject, '1', landscape)).toMatchObject({ round: true, width: 0, height: 0, subject: true });
    expect(projectRegion({ ...subject, diameter: 40 }, '8', portrait)).toMatchObject({
      round: true,
      width: 0.2,
      height: 0.1,
      subject: true,
    });
  });
  it('includes letterboxing and constrains zoom to the viewport', () => {
    const region = projectRegion(box, '8', portrait)!;
    expect(focusZoom({ width: 1000, height: 800 }, portrait, [region])).toEqual({
      currentPositionX: -180,
      currentPositionY: -800,
      currentZoom: 2,
    });
    expect(focusZoom(landscape, landscape, [projectRegion(box, '1', landscape)!])).toMatchObject({
      currentPositionX: 0,
      currentPositionY: 0,
    });
  });
  it('fits the outside edges of every box and does not zoom to the first one', () => {
    const first = projectRegion({ ...box, centerX: 80, centerY: 100, width: 40 }, '1', landscape)!;
    const last = { ...first, x: 0.7 };
    const group = [first, { ...first, x: 0.3 }, last];
    const position = focusZoom(landscape, landscape, group)!;
    expect(position.currentZoom).toBeCloseTo(1.5);
    expect(position.currentPositionX).toBeCloseTo(-140);
    expect(position.currentPositionY).toBeCloseTo(-100);
    expect(focusZoom(landscape, landscape, group.toReversed())).toEqual(position);
    expect(
      focusZoom(landscape, landscape, [
        { ...first, x: 0.05 },
        { ...last, x: 0.95 },
      ]),
    ).toBeUndefined();
  });
  it('uses the visible photo size when fitting multiple boxes in a letterboxed frame', () => {
    const top = projectRegion({ ...box, centerX: 80, centerY: 100, width: 40 }, '6', portrait)!;
    const bottom = { ...top, y: 0.8 };
    const position = focusZoom({ width: 1000, height: 800 }, portrait, [top, bottom])!;
    expect(position.currentZoom).toBeCloseTo(0.9 / 0.7);
    expect(position.currentPositionX).toBeCloseTo((1 - position.currentZoom) * 500);
    expect(position.currentPositionY).toBeCloseTo((1 - position.currentZoom) * 400);
    expect(focusZoom(landscape, landscape, estimateFocusPoints(nikon, fx))).toBeUndefined();
  });
  it('keeps zero compensation and fine tuning, and fills partial capture data from older white balance', () => {
    const settings = photoSettings(
      { whiteBalance: { mode: 'Manual', fineTune: '0 / 0' }, capture: { compensationEv: 0, temperatureK: 4300 } },
      get(t),
      'en',
    );
    expect(settings.whiteBalance).toEqual([
      ['white_balance', 'white_balance_manual'],
      ['white_balance_temperature', '4300 K'],
      ['white_balance_fine_tune', '0 / 0'],
      ['photo_review.ev', '0 EV'],
    ]);
    expect(photoSettings({ capture: { compensationEv: 0.7, wbVariant: 'Auto0' } }, get(t), 'en').whiteBalance).toEqual([
      ['white_balance', 'white_balance_auto 0'],
      ['photo_review.ev', '+0.7 EV'],
    ]);
  });
  it('rejects a fallback from a changed file, owner or visibility', () => {
    const asset = factory.asset({ checksum: 'a', hasMetadata: true });
    expect(sameSource(asset, asset)).toBe(true);
    for (const change of [{ id: 'other' }, { checksum: 'b' }, { ownerId: 'other' }, { hasMetadata: false }]) {
      expect(sameSource(asset, { ...asset, ...change })).toBe(false);
    }
    expect(sameSource({ ...asset, hasMetadata: false }, asset)).toBe(false);
  });
  it('compares all fields appearing on either photo', () => {
    expect(
      comparisonRows(
        [
          ['WB', 'auto'],
          ['ISO', '200'],
        ],
        [
          ['WB', 'auto'],
          ['EV', '0 EV'],
        ],
      ),
    ).toEqual([
      { name: 'WB', value: 'auto', old: 'auto' },
      { name: 'ISO', value: '200', old: undefined },
      { name: 'EV', value: undefined, old: '0 EV' },
    ]);
  });
  it('validates all 256 counts against the server denominator', () => {
    const bins = Array.from({ length: 256 }, () => 1);
    const histogram: Histogram = {
      pixelSource: 'embedded',
      colorSpace: 'srgb',
      algorithmVersion: 1,
      width: 16,
      height: 16,
      pixelCount: 256,
      lumaBins: bins,
      redBins: bins,
      greenBins: bins,
      blueBins: bins,
    };
    expect(validHistogram(histogram)).toBe(true);
    expect(bandRatio(histogram, bands[5])).toBe(43 / 256);
    expect(bands.reduce((sum, b) => sum + bandRatio(histogram, b), 0)).toBe(1);
    expect(validHistogram({ ...histogram, redBins: bins.slice(1) })).toBe(false);
    expect(validHistogram({ ...histogram, pixelCount: 250 })).toBe(false);
    expect(validHistogram({ ...histogram, greenBins: [-1, 3, ...bins.slice(2)] })).toBe(false);
  });
  it('measures and masks the same pixels, excluding transparent ones', () => {
    const pixels = new ImageData(
      new Uint8ClampedArray([255, 0, 0, 255, 0, 255, 0, 255, 0, 0, 255, 255, 255, 255, 255, 0, 255, 255, 255, 128]),
      5,
      1,
    );
    const sample = sampleLuma(pixels)!;
    expect([...sample.luma]).toEqual([54, 182, 18, -1, 255]);
    const mask = lumaMask(sample, bands[5]);
    expect([...mask.data.filter((_, i) => i % 4 === 3)]).toEqual([0, 0, 0, 0, 185]);
    expect(sampleLuma(new ImageData(1, 1))).toBeUndefined();
    expect(bands.map((b) => [b.lo, b.hi])).toEqual([
      [0, 42],
      [43, 84],
      [85, 127],
      [128, 170],
      [171, 212],
      [213, 255],
    ]);
  });
  it('caps sampling resolution and rejects an incorrectly oriented preview', async () => {
    const image = new Image();
    image.src =
      'data:image/svg+xml,' +
      encodeURIComponent(
        '<svg xmlns="http://www.w3.org/2000/svg" width="2400" height="1200"><rect width="2400" height="1200" fill="white"/></svg>',
      );
    await image.decode();
    expect(samplePreview(image, landscape)).toMatchObject({ width: 768, height: 384, colorSpace: 'sRGB' });
    expect(samplePreview(image, landscape, 'p3')).toMatchObject({ width: 768, height: 384, colorSpace: 'Display P3' });
    expect(samplePreview(image, portrait)).toBeUndefined();
  });
});
